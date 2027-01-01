FROM scratch AS benchmarks

WORKDIR /app
COPY --chown=10001:10001 --chmod=0555 kuda-bench /app/kuda-bench
COPY --chown=10001:10001 dist/bench /app/dist/bench
COPY --chown=10001:10001 public/gpu.js /app/public/gpu.js
COPY --chown=10001:10001 assets/brand /app/assets/brand

USER 10001:10001
ENV KUDA_SITE_ADDR=0.0.0.0:8080
EXPOSE 8080
ENTRYPOINT ["/app/kuda-bench"]

FROM debian:bookworm-slim

RUN groupadd -g 10001 kuda && useradd -u 10001 -g 10001 -M -s /usr/sbin/nologin kuda

WORKDIR /app

COPY --chmod=0755 kuda-site /app/kuda-site
COPY --chmod=0755 bin/kuda /app/bin/kuda
COPY dist /app/dist
COPY public /app/public
COPY assets /app/assets

RUN chmod 0755 /app/dist && chown -R 10001:10001 /app

USER 10001:10001

ENV PATH=/app/bin:/usr/local/bin:/usr/bin:/bin \
    HOME=/tmp \
    TMPDIR=/tmp

ENV KUDA_SITE_ADDR=0.0.0.0:8080
EXPOSE 8080

ENTRYPOINT ["/app/kuda-site"]
