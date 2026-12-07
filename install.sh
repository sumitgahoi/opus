#!/usr/bin/env bash
# Install, upgrade, or remove the Opus systemd service.
set -euo pipefail

repo=${OPUS_REPO:-sumitgahoi/opus}
service=opus

die() {
  printf '%s\n' "$*" >&2
  exit 1
}

usage() {
  cat <<'EOF'
Usage: install.sh [vX.Y.Z]

Download the binary for this machine and install the systemd unit and
config. It does not enable or start the service. When Opus is already
installed, replace the binary and the unit, and add config keys that
are not set yet.

  vX.Y.Z   release tag; the default is the latest GitHub release

Uninstall with /usr/local/bin/uninstall.sh. Set OPUS_RELEASE_BASE to
a directory or URL of release assets to install from somewhere other
than GitHub.
EOF
}

init_paths() {
  prefix=
  if [ "${OPUS_TEST:-}" = 1 ]; then
    [ -n "${OPUS_PREFIX:-}" ] || die "test mode requires OPUS_PREFIX"
    prefix=${OPUS_PREFIX%/}
  fi
  bin_path=$prefix/usr/local/bin/opus
  uninstall_path=$prefix/usr/local/bin/uninstall.sh
  unit_path=$prefix/etc/systemd/system/opus.service
  conf_dir=$prefix/etc/opus
  conf_path=$conf_dir/opus.conf
  state_dir=$prefix/var/lib/opus
}

prefixed() {
  printf '%s%s' "$prefix" "$1"
}

require_linux() {
  if [ "${OPUS_TEST:-}" = 1 ]; then
    return 0
  fi
  [ "$(uname -s)" = Linux ] || die "this installer supports Linux"
}

machine_arch() {
  local raw
  if [ "${OPUS_TEST:-}" = 1 ] && [ -n "${OPUS_ARCH:-}" ]; then
    raw=$OPUS_ARCH
  else
    raw=$(uname -m)
  fi
  case $raw in
    x86_64 | amd64) printf '%s' amd64 ;;
    aarch64 | arm64) printf '%s' arm64 ;;
    *) return 1 ;;
  esac
}

require_arch() {
  arch=$(machine_arch) || die "this installer supports linux/amd64 and linux/arm64 (this machine is $(uname -m))"
}

require_root() {
  if [ -n "$prefix" ]; then
    return 0
  fi
  [ "$(id -u)" -eq 0 ] || die "run as root: sudo ./install.sh $cmd"
  command -v systemctl >/dev/null || die "systemd is required"
}

run_systemctl() {
  if [ -n "$prefix" ]; then
    printf '%s\n' "$*" >>"$prefix/systemctl.log"
    return 0
  fi
  command systemctl "$@"
}

service_active() {
  if [ -n "$prefix" ]; then
    if [ -f "$prefix/service-active" ]; then
      return 0
    fi
    return 1
  fi
  command systemctl is-active --quiet "$service"
}

release_base() {
  local base=${OPUS_RELEASE_BASE:-}
  if [ -z "$base" ]; then
    if [ -n "$version" ]; then
      base="https://github.com/${repo}/releases/download/${version}"
    else
      base="https://github.com/${repo}/releases/latest/download"
    fi
  fi
  printf '%s' "${base%/}"
}

asset_url() {
  printf '%s/%s' "$(release_base)" "$1"
}

fetch() {
  local url=$1 dest=$2
  case $url in
    /* | file://*)
      local src=$url
      [ "${src#file://}" != "$src" ] && src=${src#file://}
      [ -f "$src" ] || die "release asset not found: $src"
      cp -- "$src" "$dest"
      ;;
    *)
      if [ "${OPUS_TEST:-}" = 1 ]; then
        die "test mode tried to download $url"
      fi
      command -v curl >/dev/null || die "curl is required to download the release"
      command curl -fsSL --retry 3 --retry-delay 1 -o "$dest" "$url"
      ;;
  esac
}

verify_sha256() {
  local file=$1 sumfile=$2 want got
  want=$(awk 'NR==1 { print $1 }' "$sumfile")
  got=$(sha256sum -- "$file" | awk '{ print $1 }')
  [ -n "$want" ] || die "checksum file is empty"
  [ "$want" = "$got" ] || die "checksum does not match"
}

trim() {
  local value=$1
  value=${value#"${value%%[![:space:]]*}"}
  value=${value%"${value##*[![:space:]]}"}
  printf '%s' "$value"
}

# key_name prints the setting name from a key=value line.
key_name() {
  local line name
  line=$(trim "$1")
  case $line in
    '' | \#*) return 1 ;;
    *=*) ;;
    *) return 1 ;;
  esac
  name=$(trim "${line%%=*}")
  [ -n "$name" ] || return 1
  printf '%s' "$name"
}

read_key() {
  local key=$1 file=$2 line name value
  [ -f "$file" ] || return 1
  while IFS= read -r line || [ -n "$line" ]; do
    name=$(key_name "$line" || true)
    [ "$name" = "$key" ] || continue
    value=$(trim "${line#*=}")
    printf '%s' "$value"
    return 0
  done <"$file"
  return 1
}

conf_source() {
  local dir src
  if [ -n "${OPUS_CONF_FILE:-}" ]; then
    printf '%s' "$OPUS_CONF_FILE"
    return 0
  fi
  dir=$(script_dir)
  for src in "$dir/deploy/opus.conf" "$dir/opus.conf"; do
    if [ -f "$src" ]; then
      printf '%s' "$src"
      return 0
    fi
  done
  return 1
}

# copy_template writes the shipped configuration to dest.
copy_template() {
  local dest=$1 src
  if src=$(conf_source); then
    cp -- "$src" "$dest"
    return 0
  fi
  fetch "$(asset_url opus.conf)" "$dest"
}

merge_template() {
  local file=$1 template line key
  template=$(mktemp)
  copy_template "$template"
  touch -- "$file"
  # A missing final newline would glue the next key onto the last line.
  if [ -s "$file" ] && [ "$(tail -c 1 -- "$file" | wc -l)" -eq 0 ]; then
    printf '\n' >>"$file"
  fi
  while IFS= read -r line || [ -n "$line" ]; do
    key=$(key_name "$line" || true)
    [ -n "$key" ] || continue
    if ! read_key "$key" "$file" >/dev/null; then
      printf '%s\n' "$line" >>"$file"
    fi
  done <"$template"
  rm -f -- "$template"
}

script_dir() {
  CDPATH= cd -- "$(dirname -- "$0")" && pwd
}

unit_source() {
  local dir src
  if [ -n "${OPUS_UNIT_FILE:-}" ]; then
    printf '%s' "$OPUS_UNIT_FILE"
    return 0
  fi
  dir=$(script_dir)
  for src in "$dir/deploy/opus.service" "$dir/opus.service"; do
    if [ -f "$src" ]; then
      printf '%s' "$src"
      return 0
    fi
  done
  return 1
}

uninstaller_source() {
  local dir src
  if [ -n "${OPUS_UNINSTALL_FILE:-}" ]; then
    printf '%s' "$OPUS_UNINSTALL_FILE"
    return 0
  fi
  dir=$(script_dir)
  src=$dir/uninstall.sh
  if [ -f "$src" ]; then
    printf '%s' "$src"
    return 0
  fi
  return 1
}

ensure_user() {
  install -d -m 0750 -- "$state_dir"
  if [ -n "$prefix" ]; then
    return 0
  fi
  if ! getent passwd "$service" >/dev/null; then
    command -v useradd >/dev/null || die "useradd is required"
    useradd --system --user-group --home-dir /var/lib/opus --shell /usr/sbin/nologin "$service"
  fi
  chown "$service:" "$state_dir"
}

finish_config() {
  # BSD chmod does not accept --; paths here never start with -.
  chmod 640 "$conf_path"
  if [ -z "$prefix" ]; then
    chown "root:$service" "$conf_path"
  fi
}

ensure_config() {
  install -d -m 0755 -- "$conf_dir"
  if [ ! -f "$conf_path" ]; then
    copy_template "$conf_path"
  fi
  merge_template "$conf_path"
  finish_config
}

install_binary() {
  local name=$1 work bin sum
  if [ "${OPUS_TEST:-}" = 1 ] && [ -z "${OPUS_RELEASE_BASE:-}" ]; then
    die "test mode requires OPUS_RELEASE_BASE"
  fi
  work=$(mktemp -d)
  bin=$work/opus
  sum=$work/opus.sha256
  # The subshell keeps a failing download from skipping this cleanup.
  if (
    fetch "$(asset_url "$name")" "$bin" &&
      fetch "$(asset_url "$name.sha256")" "$sum" &&
      verify_sha256 "$bin" "$sum" &&
      install -d -m 0755 -- "$(dirname -- "$bin_path")" &&
      install -m 0755 -- "$bin" "$bin_path"
  ); then
    rm -rf -- "$work"
  else
    rm -rf -- "$work"
    exit 1
  fi
}

install_unit() {
  local src tmp
  if src=$(unit_source); then
    :
  else
    tmp=$(mktemp)
    fetch "$(asset_url opus.service)" "$tmp"
    src=$tmp
  fi
  install -d -m 0755 -- "$(dirname -- "$unit_path")"
  install -m 0644 -- "$src" "$unit_path"
  if [ -n "${tmp:-}" ]; then
    rm -f -- "$tmp"
  fi
}

install_uninstaller() {
  local src tmp
  if src=$(uninstaller_source); then
    :
  else
    tmp=$(mktemp)
    fetch "$(asset_url uninstall.sh)" "$tmp"
    src=$tmp
  fi
  install -d -m 0755 -- "$(dirname -- "$uninstall_path")"
  install -m 0755 -- "$src" "$uninstall_path"
  if [ -n "${tmp:-}" ]; then
    rm -f -- "$tmp"
  fi
}

already_installed() {
  [ -x "$bin_path" ] && [ -f "$conf_path" ]
}

reload_unit() {
  run_systemctl daemon-reload
}

restart_if_active() {
  run_systemctl daemon-reload
  if service_active; then
    run_systemctl restart "$service"
    printf 'Restarted %s.\n' "$service"
  else
    printf 'Updated the unit. The service is not running.\n'
  fi
}

print_next_steps() {
  cat <<EOF
Next steps:
  1. Edit $conf_path
     Set music_root, authorized_users, jwt_secret, and auth_mode
     (use auth_mode=dev for POST /auth/dev/token during soft launch).
  2. systemctl enable --now $service
  3. systemctl status $service
Uninstall with $uninstall_path
EOF
}

cmd_install() {
  require_arch
  printf 'Installing Opus for linux/%s.\n' "$arch"
  ensure_user
  ensure_config
  install_binary "opus-linux-${arch}"
  install_unit
  install_uninstaller
  reload_unit
  printf 'Installed %s.\n' "$bin_path"
  print_next_steps
}

cmd_upgrade() {
  require_arch
  printf 'Upgrading Opus for linux/%s.\n' "$arch"
  ensure_user
  ensure_config
  install_binary "opus-linux-${arch}"
  install_unit
  install_uninstaller
  restart_if_active
  printf 'Replaced %s and updated %s.\n' "$bin_path" "$conf_path"
}

main() {
  local arg
  version=${OPUS_VERSION:-}
  while [ "$#" -gt 0 ]; do
    arg=$1
    shift
    case $arg in
      -h | --help)
        usage
        exit 0
        ;;
      v*)
        [ -z "$version" ] || die "one version only"
        version=$arg
        ;;
      *)
        die "unknown argument: $arg"
        ;;
    esac
  done
  init_paths
  require_linux
  require_root
  if already_installed; then
    cmd_upgrade
  else
    cmd_install
  fi
}

main "$@"
