# The engine image you run, by digest, and Antigravity CLI 1.6.4, by the
# build its download is named for, with the SHA-256 of each architecture's
# tarball.
ARG ENGINE_IMAGE
ARG AGY_BUILD=1.6.4-4620199824064512

# The fetch needs curl, which the engine image does not ship: only the binary
# leaves this stage.
FROM ${ENGINE_IMAGE} AS agy
ARG AGY_BUILD
ARG TARGETARCH
USER root
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
WORKDIR /fetch
RUN case "${TARGETARCH}" in \
      amd64) d=linux-x64; f=cli_linux_x64.tar.gz; \
        s=67034c90fbd89a50bf474a1031c2aef8a4af9233ee9bab085a103636cd417ff0 ;; \
      arm64) d=linux-arm; f=cli_linux_arm64.tar.gz; \
        s=eeade1b2b4f13bb950c1eceea202ba3ed3476ddc09a356ee442c711293361564 ;; \
      *) echo "no Antigravity CLI build for ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    curl -fsSL --retry 5 --retry-all-errors -o agy.tar.gz \
      "https://storage.googleapis.com/antigravity-public/antigravity-cli/${AGY_BUILD}/${d}/${f}"; \
    echo "${s}  agy.tar.gz" | sha256sum -c -; \
    tar -xzf agy.tar.gz antigravity; \
    install -m 0755 antigravity /agy

FROM ${ENGINE_IMAGE}
COPY --from=agy --chown=0:0 /agy /usr/local/bin/agy
# agy's updater would replace the binary the image pins, on a root it cannot
# write: with this set it contacts no updater host and writes no updater/
# directory (measured on 1.5.30). The engine sets it on every agy it starts as
# well; this covers an agy started any other way in the image.
ENV AGY_CLI_DISABLE_AUTO_UPDATE=true
