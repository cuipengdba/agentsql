#!/bin/sh
# Exercise Gateway rollback fault handling in a disposable Linux container.
set -eu
[ -f /.dockerenv ] || { echo 'Run in an isolated Docker container.' >&2; exit 1; }

source_dir=$1
scratch=$(mktemp -d)
installer="$scratch/rollback-functions.sh"
awk '
  /^restore_replacement_files\(\) \{/ { capture = 1 }
  /^apply_selinux_contexts\(\) \{/ { capture = 0 }
  capture { print }
' "$source_dir/scripts/install.sh" > "$installer"
. "$installer"

say() { printf '%s\n' "$*" ; }
warn() { printf '%s\n' "$*" >&2 ; }
systemd_available() { return 0 ; }
restore_install_state() { return 0 ; }
health_check_version() { [ "$1" = "$CURRENT_VERSION" ]; }

systemctl() {
  printf '%s\n' "$1" >> "$calls"
  case "$1" in
    is-active) return 3 ;;
    *) return 0 ;;
  esac
}

cp() {
  for copy_destination do :; done
  case "$copy_destination" in
    "$BIN_DIR/"*.rollback.*)
      echo 'Injected executable staging failure: no free space' >&2
      return 1 ;;
    "$CONFIG_PATH".rollback.*)
      if [ "$reject_config" -eq 1 ]; then
        echo 'Injected configuration staging failure' >&2
        printf 'partial' > "$copy_destination"
        return 1
      fi ;;
  esac
  command cp "$@"
}

run_case() {
  reject_config=$1
  case_dir="$scratch/case-$reject_config"
  calls="$case_dir/systemctl"
  BIN_DIR="$case_dir/bin"
  DATA_DIR="$case_dir/data"
  TMP_DIR="$case_dir/tmp"
  CONFIG_PATH="$case_dir/config.yml"
  ENV_PATH="$case_dir/env"
  YASHAN_LIB_PARENT="$case_dir/lib"
  YASHAN_LIB_DIR="$YASHAN_LIB_PARENT/yashandb"
  UNIT_PATH=/etc/systemd/system/agentsql.service
  UPGRADE_BACKUP_DIR="$case_dir/upgrade"
  mkdir -p "$BIN_DIR" "$DATA_DIR" "$YASHAN_LIB_DIR" "$TMP_DIR" "$UPGRADE_BACKUP_DIR" /etc/systemd/system
  printf '#!/bin/sh\nprintf "v5.10.0\\\\n"\n' > "$BIN_DIR/.agentsql.backup.$$"
  chmod 0755 "$BIN_DIR/.agentsql.backup.$$"
  printf 'previous ctl\n' > "$BIN_DIR/.agentsqlctl.backup.$$"
  printf 'previous unit\n' > "/etc/systemd/system/.agentsql.service.backup.$$"
  command cp "$BIN_DIR/.agentsql.backup.$$" "$UPGRADE_BACKUP_DIR/agentsql"
  command cp "$BIN_DIR/.agentsqlctl.backup.$$" "$UPGRADE_BACKUP_DIR/agentsqlctl"
  command cp "/etc/systemd/system/.agentsql.service.backup.$$" "$UPGRADE_BACKUP_DIR/agentsql.service"
  mkdir "$YASHAN_LIB_PARENT/.yashandb.backup.$$"
  printf 'previous library\n' > "$YASHAN_LIB_PARENT/.yashandb.backup.$$/driver"
  printf 'previous config\n' > "$UPGRADE_BACKUP_DIR/config.yaml"
  printf 'previous data\n' > "$UPGRADE_BACKUP_DIR/agentsql.db"
  printf 'candidate\n' > "$BIN_DIR/agentsql"
  printf 'candidate\n' > "$BIN_DIR/agentsqlctl"
  printf 'candidate\n' > "$UNIT_PATH"
  TX_KIND=upgrade
  TX_ACTIVE=1
  SERVICE_GUARD=1
  CURRENT_VERSION=v5.10.0
  OLD_AGENTSQL_PRESENT=1
  OLD_CTL_PRESENT=1
  OLD_UNIT_PRESENT=1
  OLD_YASHAN_LIB_PRESENT=1
  OLD_ACTIVE=1
  OLD_ENABLED=1
  BACKUP_CONFIG_PRESENT=1
  BACKUP_ENV_PRESENT=0
  BACKUP_DB_PRESENT=1
  BACKUP_WAL_PRESENT=0
  BACKUP_SHM_PRESENT=0
  EXTERNAL_DB_MODE=0

  if [ "$reject_config" -eq 0 ]; then
    rollback_transaction || { echo 'Rollback requires an extra executable copy.' >&2; exit 1; }
    cmp "$UPGRADE_BACKUP_DIR/agentsql" "$BIN_DIR/agentsql"
    cmp "$UPGRADE_BACKUP_DIR/agentsqlctl" "$BIN_DIR/agentsqlctl"
    cmp "$UPGRADE_BACKUP_DIR/agentsql.service" "$UNIT_PATH"
    cmp "$UPGRADE_BACKUP_DIR/config.yaml" "$CONFIG_PATH"
    cmp "$UPGRADE_BACKUP_DIR/agentsql.db" "$DATA_DIR/agentsql.db"
    grep -qx 'previous library' "$YASHAN_LIB_DIR/driver"
    grep -qx start "$calls"
  else
    if rollback_transaction; then
      echo 'A partial rollback reported success.' >&2
      exit 1
    fi
    if grep -qx start "$calls"; then
      echo 'A partial rollback restarted the Gateway.' >&2
      exit 1
    fi
    grep -qx disable "$calls"
    test ! -e "$CONFIG_PATH.rollback.$$"
    test -f "$UPGRADE_BACKUP_DIR/config.yaml"
  fi
}

run_case 0
run_case 1
echo 'PASS: Gateway rollback reuses the retained binaries and keeps an incompletely restored service stopped.'
