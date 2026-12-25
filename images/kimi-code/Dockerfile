# The engine image you run, by digest.
ARG ENGINE_IMAGE

# Node.js and Kimi Code's package tree are fetched and checked here, with a
# curl and an xz the engine image does not ship: only node and the tree leave
# this stage. node links libatomic, which the engine image's Debian does not
# ship either, so both stages install it.
FROM ${ENGINE_IMAGE} AS kimi
ARG TARGETARCH
# The newest Node.js LTS release, with the SHA-256s of its SHASUMS256.txt: the
# line Crewlet's daily check runs Kimi Code on. Crewlet's floor Node is older
# than Kimi Code's own floor, 24.15.
ARG NODE_VERSION=26.15.1
ARG NODE_SHA256_AMD64=382e7f8a496c242fcfa2063d23d7904cb5b0629a6cb059e26548f047511e41ae
ARG NODE_SHA256_ARM64=47740c479c839dec174bfffccda8207540211c4d33031759fa168472f2fa6420
USER root
RUN apt-get update && apt-get install -y --no-install-recommends curl libatomic1 xz-utils
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
WORKDIR /fetch
RUN case "${TARGETARCH}" in \
      amd64) platform=linux-x64 sha256=${NODE_SHA256_AMD64} ;; \
      arm64) platform=linux-arm64 sha256=${NODE_SHA256_ARM64} ;; \
      *) echo "no Node.js build for ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    curl -fsSLo node.tar.xz "https://nodejs.org/dist/v${NODE_VERSION}/node-v${NODE_VERSION}-${platform}.tar.xz"; \
    echo "${sha256}  node.tar.xz" | sha256sum -c -; \
    mkdir /opt/node; \
    tar -xJf node.tar.xz -C /opt/node --strip-components=1
ENV PATH=/opt/node/bin:${PATH}
# npm ci installs exactly the lock, every package checked against its
# integrity. Kimi Code's postinstall only migrates a legacy Python kimi on the
# PATH, and the optional clipboard addon is unused headless.
WORKDIR /opt/kimi-code
COPY package.json package-lock.json ./
RUN npm ci --omit=optional --ignore-scripts --no-audit --no-fund; \
    mkdir /out; \
    cp /opt/node/bin/node /out/node; \
    ln -s /opt/kimi-code/node_modules/@moonshot-ai/kimi-code/dist/main.mjs /out/kimi

FROM ${ENGINE_IMAGE}
USER root
RUN apt-get update && apt-get install -y --no-install-recommends libatomic1 \
    && rm -rf /var/lib/apt/lists/*
COPY --from=kimi --chown=0:0 /opt/kimi-code /opt/kimi-code
COPY --from=kimi --chown=0:0 /out/ /usr/local/bin/
USER crewlet
