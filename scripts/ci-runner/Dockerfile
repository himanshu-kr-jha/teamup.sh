# A GitHub Actions runner with its own Docker engine inside, so every job
# gets its own localhost ports and its own containers, apart from the other
# runners and from everything else on the machine.
FROM ubuntu:24.04
ARG RUNNER_VERSION=2.339.1
ENV DEBIAN_FRONTEND=noninteractive RUNNER_ALLOW_RUNASROOT=1
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl git jq make gcc g++ libc6-dev unzip xz-utils zip \
      postgresql-client sudo tini iptables iproute2 lsof procps netcat-openbsd \
      docker.io containerd fuse-overlayfs python3 \
      && rm -rf /var/lib/apt/lists/*
# Chromium's libraries, so `playwright install --with-deps` finds them there.
RUN apt-get update && apt-get install -y --no-install-recommends \
      libnss3 libnspr4 libatk1.0-0t64 libatk-bridge2.0-0t64 libcups2t64 libdrm2 \
      libxkbcommon0 libxcomposite1 libxdamage1 libxfixes3 libxrandr2 libgbm1 \
      libpango-1.0-0 libcairo2 libasound2t64 libatspi2.0-0t64 libxshmfence1 \
      fonts-liberation fonts-noto-color-emoji xvfb \
      && rm -rf /var/lib/apt/lists/*
RUN mkdir -p /opt/runner-dist && cd /opt/runner-dist \
 && curl -fsSL -o r.tgz https://github.com/actions/runner/releases/download/v${RUNNER_VERSION}/actions-runner-linux-x64-${RUNNER_VERSION}.tar.gz \
 && tar xzf r.tgz && rm r.tgz && ./bin/installdependencies.sh
COPY entrypoint.sh /entrypoint.sh
ENTRYPOINT ["/usr/bin/tini", "--", "/entrypoint.sh"]
