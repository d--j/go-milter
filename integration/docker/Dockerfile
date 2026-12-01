FROM golang:1-bookworm
RUN apt-get update -q \
    && apt-get install -y sudo syslog-ng sasl2-bin libsasl2-2 libsasl2-modules ssl-cert m4 expect tcl-expect cpio xz-utils \
    && mkdir /pkgs && cd /pkgs \
    && apt-get download \
       postfix sendmail sendmail-base sendmail-bin sendmail-cf sensible-mda \
       libsigsegv2 maildrop libicu72 libnsl2 \
       courier-authlib libcourier-unicode4 liblockfile-bin liblockfile1 \
       libltdl7 libwrap0 lockfile-progs \
    && dpkg --force-all -i *.deb \
    && rm -rf /pkgs /var/lib/apt/lists/*
# Stalwart for integration/mta/stalwart. Keep versions and checksums in sync with integration/mta/stalwart/release.sh
ARG STALWART_VERSION=v1.2.2
ARG STALWART_CLI_VERSION=v2.0.1
ARG STALWART_SHA256_X86_64=2c1afc7aaf809ec940e7f6edfa17d2193ad6893efd91a76e3d5d923b366583d2
ARG STALWART_SHA256_AARCH64=df635aece4c10c45a9b62a7d0b2fdcd7e4ab258191db2681d723634ee97ef37f
ARG STALWART_CLI_SHA256_X86_64=e2a4eaaeeedda22333fb971cc3f98a41743aa1946fbfefd2f23c4e37fccc81de
ARG STALWART_CLI_SHA256_AARCH64=2d62c7752d6a0ede6d64d5b302cd7e245b95cb6a94f3c93125f791952dd0a2a3
RUN arch="$(uname -m)" \
    && case "$arch" in \
       x86_64) sha="$STALWART_SHA256_X86_64" cli_sha="$STALWART_CLI_SHA256_X86_64" ;; \
       aarch64) sha="$STALWART_SHA256_AARCH64" cli_sha="$STALWART_CLI_SHA256_AARCH64" ;; \
       *) echo "no Stalwart release for $arch, the Stalwart MTA will get skipped"; exit 0 ;; \
       esac \
    && mkdir /tmp/stalwart && cd /tmp/stalwart \
    && curl -fsSL -o stalwart.tar.gz "https://github.com/stalwartlabs/stalwart/releases/download/${STALWART_VERSION}/stalwart-${arch}-unknown-linux-gnu.tar.gz" \
    && curl -fsSL -o stalwart-cli.tar.xz "https://github.com/stalwartlabs/cli/releases/download/${STALWART_CLI_VERSION}/stalwart-cli-${arch}-unknown-linux-gnu.tar.xz" \
    && printf '%s  stalwart.tar.gz\n%s  stalwart-cli.tar.xz\n' "$sha" "$cli_sha" | sha256sum -c - \
    && tar -xzf stalwart.tar.gz -C /usr/local/bin stalwart \
    && tar -xJf stalwart-cli.tar.xz -C /usr/local/bin --strip-components=1 "stalwart-cli-${arch}-unknown-linux-gnu/stalwart-cli" \
    && chmod 0755 /usr/local/bin/stalwart /usr/local/bin/stalwart-cli \
    && cd / && rm -rf /tmp/stalwart
RUN mkdir /.cache && chmod 0777 /.cache
RUN git config --global --add safe.directory /usr/src/root
COPY syslog-ng.conf /etc/syslog-ng/syslog-ng.conf
WORKDIR /usr/src/root/integration
CMD ["go", "run", "github.com/d--j/go-milter/integration/runner", "./tests"]
