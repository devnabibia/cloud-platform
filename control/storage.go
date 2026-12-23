package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

var stateDB *sql.DB
var secretAEAD cipher.AEAD

type diskState struct {
	Workloads map[string]*Workload `json:"workloads"`
	Pins      map[string]string    `json:"pins"`
	Users     map[string]User      `json:"users"`
	Audit     []AuditEvent          `json:"audit,omitempty"`
}

func initStorage() error {
	key := strings.TrimSpace(os.Getenv("SECRET_ENCRYPTION_KEY"))
	if key != "" {
		raw, err := hex.DecodeString(key)
		if err != nil || len(raw) != 32 {
			return errors.New("SECRET_ENCRYPTION_KEY must be 64 hexadecimal characters (32 bytes)")
		}
		block, err := aes.NewCipher(raw)
		if err != nil {
			return err
		}
		secretAEAD, err = cipher.NewGCM(block)
		if err != nil {
			return err
		}
	}
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		return nil
	}
	if secretAEAD == nil {
		return errors.New("SECRET_ENCRYPTION_KEY is required when DATABASE_URL is configured")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	_, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS cloud_platform_state (
		id SMALLINT PRIMARY KEY CHECK (id = 1),
		payload JSONB NOT NULL,
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
	)`)
	if err != nil {
		db.Close()
		return err
	}
	stateDB = db
	var payload []byte
	err = db.QueryRowContext(ctx, "SELECT payload FROM cloud_platform_state WHERE id = 1").Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		// One-time import from the previous JSON-file store, if it exists.
		if legacy, readErr := os.ReadFile(file); readErr == nil {
			var state diskState
			if json.Unmarshal(legacy, &state) == nil && state.Workloads != nil {
				items, pins, users, auditEvents = state.Workloads, state.Pins, state.Users, state.Audit
			} else if json.Unmarshal(legacy, &items) != nil {
				return errors.New("could not import legacy workload state")
			}
			if len(pins) == 0 {
				if b, e := os.ReadFile(file + ".pins"); e == nil {
					if e = json.Unmarshal(b, &pins); e != nil { return e }
				} else if !os.IsNotExist(e) { return e }
			}
			if len(users) == 0 {
				if b, e := os.ReadFile(file + ".users"); e == nil {
					if e = json.Unmarshal(b, &users); e != nil { return e }
				} else if !os.IsNotExist(e) { return e }
			}
			if e := decryptWorkloadEnvs(items); e != nil { return e }
			return persistState()
		} else if !os.IsNotExist(readErr) {
			return readErr
		}
		return nil
	}
	if err != nil {
		return err
	}
	var state diskState
	if err = json.Unmarshal(payload, &state); err != nil {
		return fmt.Errorf("decode PostgreSQL state: %w", err)
	}
	if state.Workloads != nil {
		items = state.Workloads
	}
	if state.Pins != nil {
		pins = state.Pins
	}
	if state.Users != nil {
		users = state.Users
	}
	auditEvents = state.Audit
	return decryptWorkloadEnvs(items)
}

func encryptValue(value string) (string, error) {
	if secretAEAD == nil {
		return "", errors.New("SECRET_ENCRYPTION_KEY must be configured before storing workload environment variables")
	}
	nonce := make([]byte, secretAEAD.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := secretAEAD.Seal(nonce, nonce, []byte(value), nil)
	return "enc:v1:" + base64.RawStdEncoding.EncodeToString(sealed), nil
}

func decryptValue(value string) (string, error) {
	if !strings.HasPrefix(value, "enc:v1:") {
		return value, nil // legacy records are migrated on the next successful save
	}
	if secretAEAD == nil {
		return "", errors.New("SECRET_ENCRYPTION_KEY is required to read encrypted workload environment variables")
	}
	sealed, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(value, "enc:v1:"))
	if err != nil || len(sealed) < secretAEAD.NonceSize() {
		return "", errors.New("invalid encrypted environment value")
	}
	nonce, ciphertext := sealed[:secretAEAD.NonceSize()], sealed[secretAEAD.NonceSize():]
	plain, err := secretAEAD.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", errors.New("could not decrypt workload environment value; check SECRET_ENCRYPTION_KEY")
	}
	return string(plain), nil
}

func cloneForStorage() (diskState, error) {
	workloads := make(map[string]*Workload, len(items))
	for id, item := range items {
		copyItem := *item
		if item.Env != nil {
			copyItem.Env = make(map[string]string, len(item.Env))
			for key, value := range item.Env {
				encrypted, err := encryptValue(value)
				if err != nil {
					return diskState{}, err
				}
				copyItem.Env[key] = encrypted
			}
		}
		workloads[id] = &copyItem
	}
	usersCopy := make(map[string]User, len(users))
	for name, user := range users {
		usersCopy[name] = user
	}
	pinsCopy := make(map[string]string, len(pins))
	for key, value := range pins {
		pinsCopy[key] = value
	}
	auditMu.Lock()
	auditCopy := append([]AuditEvent(nil), auditEvents...)
	auditMu.Unlock()
	return diskState{Workloads: workloads, Pins: pinsCopy, Users: usersCopy, Audit: auditCopy}, nil
}

func decryptWorkloadEnvs(workloads map[string]*Workload) error {
	for _, item := range workloads {
		for key, value := range item.Env {
			plain, err := decryptValue(value)
			if err != nil {
				return err
			}
			item.Env[key] = plain
		}
	}
	return nil
}

func persistState() error {
	state, err := cloneForStorage()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if stateDB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err = stateDB.ExecContext(ctx, `INSERT INTO cloud_platform_state (id, payload, updated_at)
			VALUES (1, $1::jsonb, now())
			ON CONFLICT (id) DO UPDATE SET payload = EXCLUDED.payload, updated_at = now()`, payload)
		return err
	}
	if err = os.WriteFile(file+".tmp", payload, 0600); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}
