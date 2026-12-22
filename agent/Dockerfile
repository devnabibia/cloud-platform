FROM rust:1-slim-bookworm AS b
WORKDIR /s
COPY . .
RUN cargo build --release
FROM debian:bookworm-slim
COPY --from=docker:27-cli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=b /s/target/release/agent /agent
CMD ["/agent"]
