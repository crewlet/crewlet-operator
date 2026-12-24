# The box base image: what an executor box needs besides a harness, published
# beside the engine copy by every build (RELEASING.md) and named by digest in
# an EngineClass's spec.boxPods.image (docs/reference/box-pods.md, "The box
# base image"). It carries no harness, since some harnesses' licences do not
# allow redistribution and their versions move with the engine: a box installs
# one as it starts, or an image built FROM this one carries it.
#
# Built from the engine image's own base rather than from the engine image,
# which carries the crewlet binary: nothing of Crewlet goes in a box.

# Node.js, from the newest LTS release line. Dependabot moves it within the
# line and is told to leave its major alone (.github/dependabot.yml), since the
# next major is no LTS release for its first months.
FROM node:26.15.1-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS node

# The two stages share a Debian release, so node links what this one ships.
FROM debian:trixie-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979

# The upgrade: the digest pins the base as it was built, so a Debian security
# fix published since reaches the image only here, on every build and on the
# daily rebuild; the image scan fails one that still lacks it.
# libatomic1: node links it, and the slim base does not ship it.
# The setuid and setgid bits come off every file (mount, su, passwd and the
# rest the base ships): a box runs what a model writes, and a setuid binary is
# a path from its user to root.
RUN apt-get update \
    && apt-get upgrade -y --no-install-recommends \
    && apt-get install -y --no-install-recommends ca-certificates git libatomic1 \
    && rm -rf /var/lib/apt/lists/* \
    && find / -xdev -perm /6000 -type f -exec chmod a-s {} +

# In /usr/local/bin, which a login shell searches: the engine starts a harness
# under `sh -lc`, and Debian's /etc/profile resets PATH, so a directory only an
# ENV PATH names would not be found. npm and npx are linked rather than copied,
# since a COPY of a link copies the file it names, away from its package.
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules/npm /usr/local/lib/node_modules/npm
COPY --from=node /usr/local/LICENSE /usr/share/doc/nodejs/LICENSE
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
    && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx

# The user and the home every box pod has. The pod mounts the box's own home
# over this one, so nothing may be kept in it. A real shell, unlike the engine
# image's nologin: a harness may run its commands in its user's own.
RUN useradd --uid 10001 --create-home --home-dir /home/user --shell /bin/bash user
ENV HOME=/home/user
USER 10001:10001
WORKDIR /home/user

# WHAT THE ENGINE AND A HARNESS CALL IS HERE, checked as the box's user in the
# login shell a harness is started in, on every platform the image is built
# for: node and git are run, so a library either lacks fails the build. HOME is
# the step's own, so npm leaves nothing in the image.
RUN --mount=type=tmpfs,target=/tmp \
    HOME=/tmp sh -lc 'set -eu; \
      for tool in sh cat dd wc mv mkdir rm sleep stat find xargs tr grep readlink ls awk sed head tail cksum touch \
        tar gzip git node npm npx; do \
        command -v "$tool" >/dev/null || { echo "the box has no $tool" >&2; exit 1; }; \
      done; \
      stat -L -c %i / >/dev/null; sleep 0.1; \
      node --version; npm --version; git --version; \
      setuid="$(find / -xdev -perm /6000 -type f 2>/dev/null || true)"; \
      [ -z "$setuid" ] || { echo "setuid or setgid files: $setuid" >&2; exit 1; }'
