# Build stage: compile rust-judge static release binary
FROM rust:1.86-bookworm AS builder

WORKDIR /app
COPY Cargo.toml Cargo.lock ./
COPY src ./src
RUN cargo build --release --locked

# Build isolate (IOI sandbox) from source so cgroups v2 works reliably
FROM debian:bookworm-slim AS isolate-builder
ARG ISOLATE_REF=ab9bd12ab3679e6e9bd7cd9997a874c1511ff31d
RUN apt-get update && apt-get install -y --no-install-recommends \
      git ca-certificates build-essential libcap-dev libsystemd-dev libseccomp-dev pkg-config \
    && rm -rf /var/lib/apt/lists/*
RUN git init /tmp/isolate \
    && git -C /tmp/isolate remote add origin https://github.com/ioi/isolate.git \
    && git -C /tmp/isolate fetch --depth 1 origin "$ISOLATE_REF" \
    && git -C /tmp/isolate checkout FETCH_HEAD \
    && make -C /tmp/isolate isolate \
    && make -C /tmp/isolate install

# Runtime stage: PROFILE=lite (C/C++/Py3/Pas), standard (+Java/Go/Rust/Node), or full (+PyPy3/Mono/Kotlin)
FROM debian:bookworm-slim
ARG PROFILE=full

RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates gcc g++ python3 fp-compiler unzip libcap2 libseccomp2 \
    && if [ "$PROFILE" = "standard" ] || [ "$PROFILE" = "full" ]; then \
         apt-get install -y --no-install-recommends \
           openjdk-17-jdk-headless golang-go rustc nodejs; \
       fi \
    && if [ "$PROFILE" = "full" ]; then \
         apt-get install -y --no-install-recommends \
           pypy3 mono-mcs mono-runtime kotlin || true; \
       fi \
    && if command -v go >/dev/null 2>&1; then \
         mkdir -p /opt/gocache && GOCACHE=/opt/gocache go install std && chmod -R a+rX /opt/gocache; \
       fi \
    && if command -v python3 >/dev/null 2>&1; then \
         python3 -m compileall -q /usr/lib/python3* || true; \
       fi \
    && if command -v pypy3 >/dev/null 2>&1; then \
         pypy3 -m compileall -q /usr/lib/pypy3* || true; \
       fi \
    && rm -rf /var/lib/apt/lists/*

COPY --from=isolate-builder /usr/local/bin/isolate /usr/local/bin/isolate
COPY --from=isolate-builder /usr/local/etc/isolate /usr/local/etc/isolate
COPY --from=builder /app/target/release/rust-judge /usr/local/bin/rust-judge
COPY entrypoint.sh /usr/local/bin/rust-judge-entrypoint.sh

RUN sed -i 's/^subid_user = isolate/# subid_user = isolate/' /usr/local/etc/isolate \
    && sed -i 's/^# first_uid = 60000/first_uid = 60000/' /usr/local/etc/isolate \
    && sed -i 's/^# first_gid = 60000/first_gid = 60000/' /usr/local/etc/isolate \
    && sed -i 's/^# num_boxes = 1000/num_boxes = 1000/' /usr/local/etc/isolate \
    && chmod 4755 /usr/local/bin/isolate \
    && chmod 755 /usr/local/bin/rust-judge-entrypoint.sh

WORKDIR /problems
ENTRYPOINT ["/usr/local/bin/rust-judge-entrypoint.sh"]
CMD ["--config", "/problems/judge.yml", "--host", "api", "--port", "1506"]
