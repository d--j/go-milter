# Stalwart release versions and checksums. This file gets sourced by mta.sh.
# The GitHub workflow uses the hash of this file as cache key for the downloaded binaries.
#
# When you change a version, also update the checksums in release_sha256 and the versions and the
# linux checksums in ../../docker/Dockerfile.
STALWART_VERSION=v1.2.2
STALWART_CLI_VERSION=v2.0.1

# release_sha256 prints the SHA-256 checksum of a release archive.
# We pin them here (they match the .sha256 files of the releases), so a changed release archive gets detected.
release_sha256() {
  case "$1" in
  stalwart-x86_64-unknown-linux-gnu.tar.gz) echo 2c1afc7aaf809ec940e7f6edfa17d2193ad6893efd91a76e3d5d923b366583d2 ;;
  stalwart-aarch64-unknown-linux-gnu.tar.gz) echo df635aece4c10c45a9b62a7d0b2fdcd7e4ab258191db2681d723634ee97ef37f ;;
  stalwart-x86_64-apple-darwin.tar.gz) echo 60378d7a5cf7afbea7e60f0aca866c114e6e6be35d2a6f02bf9511d9eaf7201a ;;
  stalwart-aarch64-apple-darwin.tar.gz) echo 322936b9bf923253f6fecd8e2d071aa4d6a268a5e809a92dd9d9d973c73473f3 ;;
  stalwart-cli-x86_64-unknown-linux-gnu.tar.xz) echo e2a4eaaeeedda22333fb971cc3f98a41743aa1946fbfefd2f23c4e37fccc81de ;;
  stalwart-cli-aarch64-unknown-linux-gnu.tar.xz) echo 2d62c7752d6a0ede6d64d5b302cd7e245b95cb6a94f3c93125f791952dd0a2a3 ;;
  stalwart-cli-x86_64-apple-darwin.tar.xz) echo ae415218c7f2f14e33219f7bc7eb5183bc45df910452b4e3a8952c1a1e4ffee6 ;;
  stalwart-cli-aarch64-apple-darwin.tar.xz) echo 530ba63f6e9532ae5753915bf6e8d2aff596871da3b50ba22560c1f77fdfb78d ;;
  *) return 1 ;;
  esac
}

# release_target prints the Rust target triple of the release archives for this machine
release_target() {
  case "$(uname -m)" in
  x86_64 | amd64) arch=x86_64 ;;
  aarch64 | arm64) arch=aarch64 ;;
  *) return 1 ;;
  esac
  case "$(uname -s)" in
  Linux) echo "$arch-unknown-linux-gnu" ;;
  Darwin) echo "$arch-apple-darwin" ;;
  *) return 1 ;;
  esac
}

sha256_of() {
  if command -v sha256sum >/dev/null; then
    sha256sum "$1" | cut -d ' ' -f 1
  else
    shasum -a 256 "$1" | cut -d ' ' -f 1
  fi
}

# can_download checks if we can download Stalwart on this machine
can_download() {
  release_target >/dev/null || return 1
  for tool in curl tar; do
    command -v $tool >/dev/null || return 1
  done
  command -v sha256sum >/dev/null || command -v shasum >/dev/null || return 1
  # GNU tar needs the xz executable for .tar.xz archives, bsdtar (macOS) does not
  if [ "$(uname -s)" = "Linux" ]; then
    command -v xz >/dev/null || return 1
  fi
  return 0
}

# download_release downloads the release archive $2 of the GitHub repository $1 at version $3 into directory $4
# and checks its checksum
download_release() {
  expected=$(release_sha256 "$2") || { echo "no checksum for $2"; return 1; }
  curl -fsSL --retry 3 -o "$4/$2" "https://github.com/$1/releases/download/$3/$2" || { echo "could not download $2"; return 1; }
  actual=$(sha256_of "$4/$2")
  if [ "$actual" != "$expected" ]; then
    echo "checksum mismatch for $2: expected $expected got $actual"
    return 1
  fi
}
