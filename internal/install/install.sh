#!/bin/bash
# 把这台机器接入 hop，让对方能用 ssh 登录。由 hop 生成，要用 root 执行：
#
#   bash -s -- 接入码       接入
#   bash -s                 修复：重写系统服务，让登录公钥和 hop 现在的名单一致
#   bash -s -- --check      体检，只读
#   bash -s -- --uninstall  卸载，只删除本脚本装的东西
#
# 它装的东西：
#   /etc/hop/                              这台机器自己的密钥、hop 的主机密钥、安装记录
#   用户 hop-dial                          用来连接 hop，不能登录
#   /etc/systemd/system/hop-dial.service   用系统自带的 ssh 保持连接
#   登录用户的 authorized_keys             加上能登录的人的公钥，行尾是 hop:人名
#
# Everything is inside braces, so bash runs nothing before it has read all of it.
#
# "a && b || fail" means here what it says: fail unless both work.
# shellcheck disable=SC2015
{
set -uf
exec </dev/null # stdin was this script
export LC_ALL=C
umask 022
PATH=$PATH:/usr/sbin:/usr/bin:/sbin:/bin

hop_host={{quote .Host}}
hop_port={{.Port}}
hop_known_host={{quote .KnownHost}}
site={{quote .URL}}

dir=/etc/hop
key=$dir/id_ed25519
known_hosts=$dir/known_hosts
state=$dir/state # lines of: name, user, code, created
account=hop-dial
service=hop-dial.service
unit=/etc/systemd/system/$service
script="curl -fsSL $site/install.sh | bash"

say() { printf '%s\n' "$@"; }
fail() {
  printf '%s\n' "$@" >&2
  exit 1
}
has() { command -v "$1" >/dev/null 2>&1; }

work=
# shellcheck disable=SC2329 # the trap calls it
clean_up() { [ -z "$work" ] || rm -rf "$work"; }
trap clean_up EXIT

# In memory, because it holds a copy of the key for a moment.
make_work() { [ -n "$work" ] || work=$(mktemp -d /run/hop.XXXXXX) || fail "写不了 /run"; }

# values NAME TEXT: what follows the name, on each line that starts with it.
values() {
  local word rest
  while read -r word rest; do
    [ "$word" != "$1" ] || printf '%s\n' "$rest"
  done <<<"$2"
}

# recall NAME: what the last installation wrote down.
recall() { [ ! -f "$state" ] || values "$1" "$(cat "$state")"; }

# ---- What the machine needs ----

need_root() {
  [ "$(id -u)" = 0 ] || fail "要用 root 执行。当前用户能用 sudo 的话，把命令里的 bash 换成 sudo bash 再执行一次。没有改动这台机器。"
}

need_systemd() {
  [ -d /run/systemd/system ] && has systemctl && has systemd-run ||
    fail "这台机器没有使用 systemd。hop 靠它保持连接，所以没法接入。没有改动这台机器。"
}

problems=()

# package DEBIAN REDHAT: how to install one.
package() {
  if has apt-get; then
    echo "apt-get install -y $1"
  elif has dnf; then
    echo "dnf install -y $2"
  elif has yum; then
    echo "yum install -y $2"
  else
    echo "用系统的包管理器安装 openssh"
  fi
}

look_for_programs() {
  local program
  if ! has ssh || ! has ssh-keygen; then
    problems+=("没有 ssh 和 ssh-keygen 命令。安装：$(package openssh-client openssh-clients)")
  fi
  has sshd || problems+=("没有 sshd，登录要靠它。安装并启动：$(package openssh-server openssh-server)")
  for program in getent useradd userdel runuser timeout sha256sum; do
    has "$program" || problems+=("没有 $program 命令")
  done
}

# greet HOST PORT: sets greeting to the first line that a server sends, or else
# to why there is none.
greet() {
  # shellcheck disable=SC2016
  greeting=$(timeout 10 bash -c 'exec 3<>"/dev/tcp/$1/$2" && IFS= read -r line <&3 && printf %s "$line"' _ "$1" "$2" 2>&1)
  case $greeting in
    SSH-*) return 0 ;;
    '') greeting="没有回应" ;;
    *'Connection refused'*) greeting="连接被拒绝" ;;
    *'timed out'*) greeting="没有回应" ;;
    *'ame or service not known'* | *'name resolution'* | *'o address associated'*) greeting="查不到这个域名" ;;
    *unreachable* | *'No route'*) greeting="网络不通" ;;
    *) greeting="它的回应是：${greeting##*: }" ;;
  esac
  return 1
}

# sshd_settings USER: what applies to this user's logins through hop.
sshd_settings() {
  local settings missing
  if settings=$(test_sshd "$1"); then
    say "$settings"
    return 0
  fi
  # Debian and Ubuntu have this directory only once sshd has run since the start.
  missing=${settings##*Missing privilege separation directory: }
  if [ "$missing" = /run/sshd ] && mkdir -m 755 "$missing" 2>/dev/null; then
    settings=$(test_sshd "$1")
    set -- $?
    rmdir "$missing"
    say "$settings"
    return "$1"
  fi
  say "$settings"
  return 1
}
test_sshd() {
  local settings
  settings=$("$(command -v sshd)" -T -C "user=$1,host=localhost,addr=127.0.0.1,laddr=127.0.0.1,lport=22" 2>&1)
  set -- $?
  say "${settings//$'\r'/}" # its errors end with one
  return "$1"
}

# find_sshd: sets sshd_target to where the machine's sshd answers. 127.0.0.1 is
# tried first: it stays the same when the network changes.
find_sshd() {
  local settings address host='' port='' local_first=() others=()
  sshd_target=
  reason=
  if ! settings=$(sshd_settings root); then
    reason="sshd 的配置有错误，它自己说：$settings"
    return 1
  fi
  while read -r address _; do
    port=${address##*:}
    host=${address%:*}
    host=${host#[}
    host=${host%]}
    case $host in
      0.0.0.0) host=127.0.0.1 ;;
      ::) host=::1 ;;
    esac
    if [ "$host" = 127.0.0.1 ]; then local_first+=("$host $port"); else others+=("$host $port"); fi
  done <<<"$(values listenaddress "$settings")"
  for address in ${local_first[@]+"${local_first[@]}"} ${others[@]+"${others[@]}"}; do
    read -r host port <<<"$address"
    if greet "$host" "$port"; then
      case $host in *:*) host="[$host]" ;; esac
      sshd_target=$host:$port
      return 0
    fi
    reason=${reason:-"sshd 没有响应（$host 的 $port 端口：$greeting）。先让它运行起来：systemctl restart $(sshd_unit)"}
  done
  return 1
}

sshd_unit() { if has apt-get; then echo ssh; else echo sshd; fi; }

# listed USER PATTERN…: whether sshd takes one of its patterns for this user,
# coming through hop.
listed() {
  local user=$1 pattern host
  shift
  for pattern in "$@"; do
    host='*'
    if [[ $pattern == *@* ]]; then
      host=${pattern##*@}
      pattern=${pattern%@*}
    fi
    # shellcheck disable=SC2053
    if [[ $user == $pattern ]] && [[ 127.0.0.1 == $host || localhost == $host ]]; then return 0; fi
  done
  return 1
}

# locate_keys USER SETTINGS: sets home and keys_file.
locate_keys() {
  home=$(getent passwd "$1" | cut -d: -f6)
  read -r keys_file _ <<<"$(values authorizedkeysfile "$2")"
  [ -n "$home" ] && [ "$keys_file" != none ] || return 1
  keys_file=${keys_file:-.ssh/authorized_keys} # sshd does not say if its configuration is broken
  keys_file=${keys_file//%h/$home}
  keys_file=${keys_file//%u/$1}
  keys_file=${keys_file//%%/%}
  case $keys_file in /*) ;; *) keys_file=$home/$keys_file ;; esac
}

# can_log_in USER: whether sshd would let the user in with a public key. Sets
# keys_file and home, or else reason.
can_log_in() {
  local shell settings group allowed=1 member='' users groups path owner mode
  if ! getent passwd "$1" >/dev/null; then
    reason="这台机器上没有 $1 这个用户"
    return 1
  fi
  shell=$(getent passwd "$1" | cut -d: -f7)
  case $shell in
    */nologin | */false)
      reason="用户 $1 不能登录，它的登录 shell 是 $shell"
      return 1
      ;;
  esac
  settings=$(sshd_settings "$1")
  if [ "$(values pubkeyauthentication "$settings")" = no ]; then
    reason="sshd 不允许用公钥登录（PubkeyAuthentication no）"
    return 1
  fi
  if [ "$1" = root ]; then
    case $(values permitrootlogin "$settings") in
      no | forced-commands-only)
        reason="sshd 禁止 root 登录（PermitRootLogin $(values permitrootlogin "$settings")）"
        return 1
        ;;
    esac
  fi
  users=$(values allowusers "$settings")
  groups=$(values allowgroups "$settings")
  # shellcheck disable=SC2046,SC2086 # lists of patterns, and set -f is on
  {
    if [ -n "$users" ] && ! listed "$1" $users; then allowed=''; fi
    if listed "$1" $(values denyusers "$settings"); then allowed=''; fi
    for group in $(id -Gn "$1"); do
      if listed "$group" $groups; then member=1; fi
      if listed "$group" $(values denygroups "$settings"); then allowed=''; fi
    done
    if [ -n "$groups" ] && [ -z "$member" ]; then allowed=''; fi
  }
  if [ -z "$allowed" ]; then
    reason="sshd 的配置不允许用户 $1 登录（AllowUsers、DenyUsers、AllowGroups、DenyGroups）"
    return 1
  fi
  if ! locate_keys "$1" "$settings"; then
    reason="sshd 不从文件里读公钥（AuthorizedKeysFile none）"
    return 1
  fi
  [ "$(values strictmodes "$settings")" != no ] || return 0
  for path in "$home" "${keys_file%/*}" "$keys_file"; do
    [ -e "$path" ] || continue
    read -r owner group mode <<<"$(stat -L -c '%U %G %a' "$path")"
    # Debian lets a group write that is only the user's own.
    if [ -e /etc/debian_version ] && [ "$group" = "$1" ]; then mode=$((8#$mode & ~8#020)); else mode=$((8#$mode)); fi
    if [ "$owner" != "$1" ] && [ "$owner" != root ]; then
      reason="$path 属于用户 $owner，sshd 会忽略 $1 的公钥。修正：chown $1 $path"
      return 1
    fi
    if [ $((mode & 8#022)) != 0 ]; then
      reason="$path 允许别的用户写入，sshd 会忽略 $1 的公钥。修正：chmod go-w $path"
      return 1
    fi
  done
}

# look_at_machine: adds what is missing to problems.
look_at_machine() {
  look_for_programs
  has sshd || return 0
  if ! find_sshd; then
    problems+=("$reason")
  elif [ -z "$(host_keys)" ]; then
    problems+=("读不到 sshd 的主机密钥")
  fi
  # Whom people log in as is not known yet, and an exception may be made for them.
  if [ "$(values pubkeyauthentication "$(sshd_settings root)")" = no ] && ! sshd_has_exceptions; then
    problems+=("sshd 不允许用公钥登录。在 /etc/ssh/sshd_config 里改成 PubkeyAuthentication yes，再执行 systemctl restart $(sshd_unit)")
  fi
}

sshd_has_exceptions() { grep -qirsE '^[[:space:]]*match[[:space:]]' /etc/ssh/sshd_config /etc/ssh/sshd_config.d; }

look_at_network() {
  greet "$hop_host" "$hop_port" ||
    problems+=("连不上 $hop_host 的 $hop_port 端口（$greeting）。请在防火墙上放行这台机器到它的 TCP 连接")
}

# ---- Talking to hop ----

host_keys() {
  local file type blob
  while read -r file; do
    read -r type blob _ <<<"$(cat "$file.pub" 2>/dev/null || ssh-keygen -y -f "$file" 2>/dev/null)"
    [ -z "${blob-}" ] || printf 'host-key %s %s\n' "$type" "$blob"
  done <<<"$(values hostkey "$(sshd_settings root)")"
}

os_name() {
  # shellcheck disable=SC1091
  (. /etc/os-release 2>/dev/null && [ -n "${NAME-}" ] && printf %s "${NAME% GNU/Linux} ${VERSION_ID-}") || uname -s
}

# ask KEY COMMAND [FILE]: sets answer, or error. Returns the exit code of hop: 3
# if it does not accept the code or key, and 255 if there was no answer.
ask() {
  make_work
  install -m 600 "$1" "$work/key" && say "$hop_known_host" >"$work/known_hosts" || fail "写不了 /run"
  answer=$(timeout 60 ssh -F /dev/null -T -i "$work/key" -p "$hop_port" \
    -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes \
    -o UserKnownHostsFile="$work/known_hosts" -o GlobalKnownHostsFile=/dev/null \
    -o ConnectTimeout=15 -o ServerAliveInterval=15 -o LogLevel=ERROR \
    "enroll@$hop_host" "$2" <"${3-/dev/null}" 2>"$work/error")
  local code=$?
  error=$(tail -n 1 "$work/error")
  rm -f "$work/key"
  return $code
}

# ---- Installing ----

changed= # whether the service has to start again
done_now=() # for the summary

# put FILE MODE TEXT: writes the file, unless it is like that already.
put() {
  local temp
  if [ ! -f "$1" ] || [ "$(cat "$1")" != "$3" ]; then
    temp=$(mktemp "$1.XXXXXX") && say "$3" >"$temp" && chmod "$2" "$temp" && mv -f "$temp" "$1" || {
      rm -f "${temp:-/nonexistent}"
      fail "写不了 $1。解决后重新执行同一条命令。"
    }
    changed=1
    done_now+=("写好了 $1")
  fi
}

unit_text() {
  cat <<EOF
[Unit]
Description=Keeps this machine connected to hop
Wants=network-online.target
After=network-online.target
StartLimitIntervalSec=0

[Service]
User=$account
ExecStart={{.Dial}}
Restart=always
RestartSec=10

[Install]
WantedBy=multi-user.target
EOF
}

# install_service KEY
install_service() {
  if ! getent passwd "$account" >/dev/null; then
    useradd --system --user-group --no-create-home --home-dir /nonexistent --shell "$(command -v nologin || echo /bin/false)" "$account" ||
      fail "建不了用户 $account。解决后重新执行同一条命令。"
    done_now+=("新建了用户 $account")
    changed=1
  fi
  install -d -m 755 "$dir"
  if [ "$1" != "$key" ] && ! cmp -s "$1" "$key"; then
    install -o root -g "$account" -m 640 "$1" "$key.new" && mv -f "$key.new" "$key" || fail "写不了 $key。解决后重新执行同一条命令。"
    changed=1
  fi
  chown "root:$account" "$key" && chmod 640 "$key"
  put "$known_hosts" 644 "$hop_known_host"
  put "$unit" 644 "$(unit_text)"
  chmod 644 "$known_hosts" "$unit"
}

# The service may be what carries this very login, so it starts again only after
# the script has ended.
start_service() {
  [ -z "$changed" ] || systemctl daemon-reload
  systemctl --quiet is-enabled "$service" 2>/dev/null || systemctl --quiet enable "$service" 2>/dev/null ||
    fail "启用不了系统服务 $service，原因见：systemctl enable $service"
  if [ "$(systemctl is-active "$service")" != active ]; then
    systemctl restart --no-block "$service"
    done_now+=("启动了系统服务 $service")
  elif [ -n "$changed" ]; then
    systemd-run --quiet --on-active=2 --timer-property=AccuracySec=100ms "$(command -v systemctl)" restart "$service"
    done_now+=("系统服务 $service 会在 2 秒后重启。经 hop 的登录会断开，约 10 秒后可以重新登录")
  fi
}

# sync_keys FILE LINE…: makes the lines of hop in an authorized_keys file exactly
# these and says what it did. It runs as the user whose file it is. Other lines
# stay as they are, and a key that is there already is not added again.
# shellcheck disable=SC2329 # set_keys passes it to another bash
sync_keys() {
  set -uf
  umask 077
  local file=$1 line word wanted blob name found removed='' kept='' missing='' added='' present=' ' temp
  local comment='[[:space:]]hop:([^[:space:]]+)[[:space:]]*$'
  shift
  if [ -L "$file" ]; then file=$(readlink -f "$file") || return 1; fi
  if [ ! -e "$file" ]; then
    [ $# -gt 0 ] || return 0
    if [ ! -d "${file%/*}" ]; then mkdir "${file%/*}" && echo "created ${file%/*}" || return 1; fi
    : >"$file" && echo "created $file" || return 1
  fi
  [ -r "$file" ] || { echo "读不了 $file"; return 1; }
  while IFS= read -r line || [ -n "$line" ]; do
    if [[ ! $line =~ ^[[:space:]]*# ]]; then
      if [[ $line =~ $comment ]]; then
        name=${BASH_REMATCH[1]}
        found=
        for wanted in "$@"; do # an administrator may have put options in front
          if [[ $line == "$wanted" || $line == *[[:space:]]"$wanted" ]]; then found=1; fi
        done
        if [ -z "$found" ]; then
          removed+="removed $name"$'\n'
          continue
        fi
      fi
      for word in $line; do
        case $word in AAAA*) present+="$word " ;; esac
      done
    fi
    kept+=$line$'\n'
  done <"$file"
  for wanted in "$@"; do
    read -r _ blob name <<<"$wanted"
    if [[ $present != *" $blob "* ]]; then
      missing+=$wanted$'\n'
      added+="added ${name#hop:}"$'\n'
    fi
  done
  if [ -n "$removed" ]; then
    temp=$(mktemp "$file.XXXXXX") || return 1
    cp -p "$file" "$temp" && printf %s "$kept$missing" >"$temp" && mv -f "$temp" "$file" || {
      rm -f "$temp"
      return 1
    }
  elif [ -n "$missing" ]; then
    if [ -n "$(tail -c 1 "$file")" ]; then echo >>"$file" || return 1; fi
    printf %s "$missing" >>"$file" || return 1
  fi
  printf %s "$removed$added"
}

# set_keys USER LINE…: for the user whose keys_file and home can_log_in has set.
# Sets key_changes and created.
set_keys() {
  local user=$1 as=$1 path
  shift
  case $keys_file in "$home"/*) ;; *) as=root ;; esac
  key_changes=$(cd / && runuser -u "$as" -- bash -c "$(declare -f sync_keys); sync_keys \"\$@\"" _ "$keys_file" "$@" 2>&1) || {
    reason="改不了 $keys_file：$key_changes"
    return 1
  }
  while read -r path; do
    [ -n "$path" ] || continue
    created+=("$path")
    if [ "$as" != "$user" ]; then chmod go+rX "$path"; fi
  done <<<"$(values created "$key_changes")"
  [ -z "$key_changes" ] || ! has restorecon || restorecon "${keys_file%/*}" "$keys_file" 2>/dev/null || true
}

# people WORD: the names in key_changes, in one line.
people() { values "$1" "$key_changes" | paste -sd ' ' - | sed 's/ /、/g'; }

# remove_keys USER: takes the keys of hop away again, and what was created for them.
remove_keys() {
  local path
  locate_keys "$1" "$(sshd_settings "$1")" || return 0
  set_keys "$1" || return 1
  [ -z "$(people removed)" ] || done_now+=("从 $1 的登录公钥里删掉了 $(people removed)")
  while read -r path; do
    case $path in
      '') ;;
      "$keys_file") [ -s "$path" ] || rm -f "$path" ;;
      *) rmdir "$path" 2>/dev/null ;;
    esac
  done <<<"$(recall created | sort -r)"
}

# finish NAME USER CODE LINE…: the login keys and the notes, after install_service.
finish() {
  local name=$1 user=$2 code=$3 before text path
  shift 3
  before=$(recall user)
  created=()
  if [ -n "$before" ] && [ "$before" != "$user" ]; then
    remove_keys "$before" && can_log_in "$user" || fail "$reason"
  elif [ -n "$before" ]; then
    while read -r path; do [ -z "$path" ] || created+=("$path"); done <<<"$(recall created)"
  fi
  if [ $# -gt 0 ]; then
    set_keys "$user" "$@" || fail "$reason。解决后重新执行同一条命令。"
    [ -z "$(people added)" ] || done_now+=("给用户 $user 加上了登录公钥：$(people added)")
    [ -z "$(people removed)" ] || done_now+=("从用户 $user 的登录公钥里删掉了：$(people removed)")
  fi
  text="name $name"$'\n'"user $user"$'\n'"code $code"
  for path in ${created[@]+"${created[@]}"}; do text+=$'\n'"created $path"; done
  if [ "$(cat "$state" 2>/dev/null)" != "$text" ]; then
    (umask 077 && say "$text" >"$state.new") && mv -f "$state.new" "$state" || fail "写不了 $state。解决后重新执行同一条命令。"
  fi
}

print_problems() {
  printf '%s\n' "$1" >&2
  printf '%s\n' "${problems[@]/#/- }" >&2
  exit 1
}

# ---- The four ways to use the script ----

enroll() {
  local code mark pending new_key='' new_dir='' name user before line keys=()
  code=$(printf %s "$1" | tr -cd '[:alnum:]' | tr '[:lower:]' '[:upper:]')
  need_root
  need_systemd
  [ ${#code} = 8 ] || fail "接入码是 8 个字母和数字，例如 7F3K-92QD，这里收到的是 $1。请核对命令。没有改动这台机器。"
  look_at_machine
  look_at_network
  [ ${#problems[@]} = 0 ] || print_problems "这台机器还不能接入，没有改动任何东西。先解决下面的问题，再执行同一条命令："

  # The key is kept if hop does not answer: it may have used up the code for it.
  # The same command gets the same key back, even after it has worked.
  mark=$(printf %s "$code" | sha256sum | cut -c1-16)
  pending=$dir/pending-$mark
  if [ ! -d "$dir" ]; then
    new_dir=1
    install -d -m 755 "$dir" || fail "写不了 $dir"
  fi
  if [ ! -s "$pending" ]; then
    new_key=1
    if [ -s "$key" ] && [ "$(recall code)" = "$mark" ]; then
      install -m 600 "$key" "$pending"
    else
      rm -f "$pending.new" "$pending.new.pub"
      ssh-keygen -q -t ed25519 -N '' -C hop -f "$pending.new" && rm -f "$pending.new.pub" && mv -f "$pending.new" "$pending"
    fi || {
      undo
      fail "生成不了密钥。没有改动这台机器。"
    }
  fi

  make_work
  {
    say "hostname $(uname -n)" "os $(os_name)" "arch $(uname -m)"
    host_keys
  } >"$work/report"
  ask "$pending" "$code" "$work/report"
  case $? in
    0) ;;
    3)
      new_key=1
      undo
      fail "接入码无效、已过期或已用过，请向对方要一条新命令。没有改动这台机器。"
      ;;
    2 | 4 | 5)
      undo
      fail "hop 没有接受登记：$error。没有改动这台机器。"
      ;;
    *)
      case $error in *'verification failed'*)
        undo
        fail "$hop_host 的主机密钥和这个脚本里的不一样，可能有人在中间冒充 hop，已经停止。没有改动这台机器。请告诉对方。"
        ;;
      esac
      fail "没有收到 hop 的答复${error:+（$error）}。请重新执行同一条命令，不会算第二次使用。"
      ;;
  esac
  name=$(values name "$answer")
  user=$(values user "$answer")
  if ! can_log_in "$user"; then
    new_key=1
    undo
    fail "登录不了：$reason。" \
      "所以没有接入，也没有改动这台机器。先改好上面的问题，或者决定换一个用户登录，然后请对方执行这两条命令，把新的接入命令发给你：" \
      "" \
      "  ssh hop refuse $name" \
      "  ssh hop invite $name --user 用户名"
  fi

  before=$(recall name)
  while read -r line; do [ -z "$line" ] || keys+=("$line"); done <<<"$(values key "$answer")"
  install_service "$pending"
  finish "$name" "$user" "$mark" ${keys[@]+"${keys[@]}"}
  find "$dir" -maxdepth 1 -name 'pending-*' -delete
  start_service
  [ ${#done_now[@]} = 0 ] || say "做了这些：" "${done_now[@]/#/- }" ""
  say "已经登记，这台机器在 hop 里叫 $name，登录用户是 $user。" \
    "" \
    "核对码：$(values check "$answer")" \
    "" \
    "把核对码发给给你命令的人。确认后会自动连上，不用再操作。"
  if [ -n "$before" ] && [ "$before" != "$name" ]; then
    say "" "它原来叫 $before，那条记录不再有用，请对方执行：ssh hop revoke $before"
  fi
}

# undo: removes what enroll has made so far.
undo() {
  [ -z "$new_key" ] || rm -f "$pending" "$pending.new" "$pending.new.pub"
  [ -z "$new_dir" ] || rmdir "$dir" 2>/dev/null
}

not_enrolled() {
  if [ -n "$(find "$dir" -maxdepth 1 -name 'pending-*' 2>/dev/null)" ]; then
    reason="登记还没有完成。请重新执行上次的接入命令。"
  else
    reason="这台机器还没有接入 hop。请向管理 hop 的人要一条接入命令。"
  fi
}

repair() {
  local code user line keys=() incomplete=''
  need_root
  need_systemd
  if [ ! -s "$key" ]; then
    not_enrolled
    fail "$reason"
  fi
  look_at_machine
  [ ${#problems[@]} = 0 ] || print_problems "还不能修复，没有改动任何东西。先解决下面的问题："
  ask "$key" keys
  code=$?
  [ $code != 3 ] || fail "hop 不接受这台机器的密钥，它可能已经被吊销，或者到期了。没有改动任何东西。" \
    "要重新接入，请对方执行 ssh hop invite 名字，把得到的命令发给你。"
  install_service "$key"
  if [ $code = 0 ]; then
    while read -r line; do [ -z "$line" ] || keys+=("$line"); done <<<"$(values key "$answer")"
    user=$(values user "$answer")
    if ! can_log_in "$user"; then
      incomplete="登录公钥没有改动，因为登录不了：$reason"
    else
      [ ${#keys[@]} -gt 0 ] || incomplete="hop 给的名单是空的，所以登录公钥没有改动"
      finish "$(values name "$answer")" "$user" "$(recall code)" ${keys[@]+"${keys[@]}"}
    fi
  else
    greet "$hop_host" "$hop_port" && greeting=$error
    incomplete="登录公钥没有改动，因为没能从 $hop_host 的 $hop_port 端口取到名单（$greeting）"
  fi
  start_service
  if [ ${#done_now[@]} -gt 0 ]; then
    say "修复了：" "${done_now[@]/#/- }"
  elif [ -z "$incomplete" ]; then
    say "没有需要修复的，什么都没改。"
  fi
  [ -z "$incomplete" ] || fail "$incomplete。" "查看哪里有问题：$script -s -- --check"
}

faults=0
good() { say "[正常] $1"; }
bad() {
  say "[异常] $1"
  shift
  [ $# = 0 ] || printf '       %s\n' "$@"
  faults=$((faults + 1))
}
hint() { say "[提示] $1"; }

check() {
  local user name code reachable='' target
  need_root
  need_systemd
  if [ ! -s "$key" ]; then
    not_enrolled
    say "$reason"
    look_at_machine
    look_at_network
    [ ${#problems[@]} = 0 ] || print_problems "另外，先解决下面的问题才能接入："
    say "接入需要的条件都满足。"
    exit 1
  fi
  name=$(recall name)
  user=$(recall user)
  say "检查这台机器和 hop 之间的每一步。它在 hop 里叫 ${name:-（没有记录）}。" ""

  if greet "$hop_host" "$hop_port"; then
    reachable=1
    good "能连上 $hop_host 的 $hop_port 端口"
  elif has curl && curl -fsS -o /dev/null --max-time 15 "$site/healthz" 2>/dev/null; then
    bad "连不上 $hop_host 的 $hop_port 端口（$greeting），但能访问 $site" "网络是通的，只有这个端口被拦。请在防火墙上放行这台机器到它的 TCP 连接。"
  else
    bad "连不上 $hop_host 的 $hop_port 端口（$greeting），也访问不了 $site" "请检查这台机器能不能上网，以及防火墙是否拦了到 $hop_host 的连接。恢复后会自己连上。"
  fi

  code=
  if [ -n "$reachable" ]; then
    ask "$key" keys
    code=$?
    case $code in
      0) good "hop 认得这台机器" ;;
      3) bad "hop 不接受这台机器的密钥，它可能已经被吊销，或者到期了" "要重新接入，请对方执行 ssh hop invite 名字，把得到的命令发给你。" ;;
      5) hint "刚才问得太频繁，没有核对名单。一分钟后再执行一次" ;;
      *) bad "hop 没有正常回答：$error" ;;
    esac
  fi

  check_service "$reachable" "$code"

  target=$(sed -n 's/^ExecStart=.* -R 22:\([^ ]*\) .*/\1/p' "$unit" 2>/dev/null)
  if ! find_sshd; then
    bad "$reason"
  elif [ -n "$target" ] && [ "$target" != "$sshd_target" ]; then
    bad "sshd 现在监听 $sshd_target，系统服务里写的是 $target" "修复：$script"
  else
    good "sshd 有响应（$sshd_target）"
  fi

  if [ "$code" = 0 ]; then
    user=$(values user "$answer")
    check_keys "$user"
  elif [ -n "$user" ]; then
    if can_log_in "$user"; then
      hint "没有拿到 hop 的名单，所以没有核对用户 $user 的登录公钥"
    else
      bad "登录不了：$reason"
    fi
  fi
  check_penalties

  say ""
  if [ $faults = 0 ]; then
    if [ "$user" = root ]; then say "结论：一切正常，对方可以登录：ssh $name.hop"; else say "结论：一切正常，对方可以登录：ssh $user@$name.hop"; fi
  else
    say "结论：有 $faults 处异常。从第一处开始处理，然后再检查一次：$script -s -- --check"
    exit 1
  fi
}

# check_service REACHABLE CODE
check_service() {
  local line why='' active
  if [ ! -f "$unit" ]; then
    bad "没有系统服务 $service" "修复：$script"
    return
  fi
  if [ "$(systemctl is-active "$service")" = active ]; then
    sleep 5 # one that is turned away ends within that time
  fi
  active=$(systemctl is-active "$service")
  if [ "$active" = active ]; then
    if [ -z "$1" ]; then bad "系统服务 $service 在运行，但是连不上 hop" "第一处异常解决后，它会自己连上。"; else good "系统服务 $service 在运行"; fi
    systemctl --quiet is-enabled "$service" 2>/dev/null || bad "系统服务 $service 没有设成开机启动，重启机器后就连不上了" "修复：$script"
    return
  fi
  if [ "$active" != activating ]; then
    bad "系统服务 $service 没有在运行" "修复：$script"
    return
  fi
  while IFS= read -r line; do
    case $line in
      *'Failed at step EXEC'*) why="启动不了 ssh 命令" ;;
      *'Permission denied (publickey'*) why="hop 没有放行" ;;
      *'verification failed'*) why="hop 的主机密钥和安装时不同" ;;
      *'port forwarding failed'*) why="重复连接" ;;
      ssh:* | *'Connection '* | *'Timeout'*) why="连接断开（$line）" ;;
    esac
  done <<<"$(journalctl -u "$service" -n 10 -o cat --no-pager 2>/dev/null)"
  case $why in
    启动不了*)
      if [ "$(getenforce 2>/dev/null)" = Enforcing ]; then
        bad "系统服务 $service 启动不了 ssh 命令，被 SELinux 拦住了" "查看被拦的记录：ausearch -m avc -ts recent"
      else
        bad "系统服务 $service 启动不了 ssh 命令" "查看记录：journalctl -u $service"
      fi
      ;;
    'hop 没有放行')
      if [ "$2" = 0 ]; then
        bad "对方还没有确认这台机器，所以连不上" "请对方执行 ssh hop confirm，核对码在接入时显示过。确认后约 10 秒自动连上。"
      else
        bad "系统服务 $service 一直在重试，因为 hop 不接受这台机器的密钥"
      fi
      ;;
    重复连接) bad "hop 说已经有另一台机器在用同一把密钥连接" "常见原因是这台机器是克隆出来的。请对方另外生成一条接入命令，在其中一台上执行。" ;;
    *主机密钥*) bad "系统服务 $service 连不上：$why" "修复：$script" ;;
    *) bad "系统服务 $service 一直在重试${why:+，$why}" "查看记录：journalctl -u $service" ;;
  esac
}

# check_keys USER: compares with the list that ask has fetched.
check_keys() {
  local line blob name missing='' extra='' present=' ' word
  if ! can_log_in "$1"; then
    bad "登录不了：$reason"
    return
  fi
  while IFS= read -r line; do
    [[ ! $line =~ ^[[:space:]]*# ]] || continue
    for word in $line; do
      case $word in AAAA*) present+="$word " ;; esac
    done
    if [[ $line =~ [[:space:]]hop:([^[:space:]]+)[[:space:]]*$ ]]; then
      name=${BASH_REMATCH[1]}
      [[ $'\n'$answer$'\n' == *" hop:$name"$'\n'* ]] || extra+="、$name"
    fi
  done <<<"$(cat "$keys_file" 2>/dev/null)"
  while read -r _ blob name; do
    [ -n "$name" ] || continue
    [[ $present == *" $blob "* ]] || missing+="、${name#hop:}"
  done <<<"$(values key "$answer")"
  if [ -n "$missing" ]; then
    bad "用户 $1 的登录公钥里缺了这些人的：${missing#、}" "修复：$script"
  fi
  if [ -n "$extra" ]; then
    bad "这些人已经从 hop 移除，但用户 $1 的登录公钥里还有他们的：${extra#、}" "修复：$script"
  fi
  [ -n "$missing$extra" ] || good "用户 $1 可以用公钥登录，公钥和 hop 的名单一致"
}

check_penalties() {
  local settings exempt address=${sshd_target%:*}
  settings=$(sshd_settings root)
  case $(values persourcepenalties "$settings") in '' | no) return ;; esac
  address=${address#[}
  address=${address%]}
  address=${address:-127.0.0.1}
  exempt=,$(values persourcepenaltyexemptlist "$settings" | tr -d ' '),
  # When systemd listens for sshd, IPv4 addresses can look like this to it.
  [[ $address == *:* ]] || address+=,::ffff:$address
  [[ $exempt != *",${address%,*},"* || $exempt != *",${address#*,},"* ]] || return 0
  hint "有人连续几次登录失败时，sshd 会暂时拒绝所有经 hop 的登录，最长 10 分钟。多人登录的机器可以在 /etc/ssh/sshd_config 里加一行 PerSourcePenaltyExemptList $address，再重启 sshd。如果有别的工具把登录端口暴露到外面，就不要加"
}

uninstall() {
  local name user home task
  need_root
  need_systemd
  if [ ! -e "$dir" ] && [ ! -e "$unit" ] && ! getent passwd "$account" >/dev/null; then
    say "这台机器上没有 hop 装的东西，没有要删除的。"
    exit 0
  fi
  name=$(recall name)
  if [ -n "$(recall user)" ]; then
    remove_keys "$(recall user)" || fail "$reason。还没有删除其他东西，解决后再执行一次。"
  else # without notes, look at everybody
    while IFS=: read -r user _ _ _ _ home _; do
      grep -qsE '[[:space:]]hop:[^[:space:]]+[[:space:]]*$' "$home/.ssh/authorized_keys" || continue
      remove_keys "$user" || fail "$reason。还没有删除其他东西，解决后再执行一次。"
    done </etc/passwd
  fi
  find "$dir" -maxdepth 1 \( -name 'id_ed25519*' -o -name 'known_hosts*' -o -name 'state*' -o -name 'pending-*' \) -delete 2>/dev/null
  rmdir "$dir" 2>/dev/null
  if [ -d "$dir" ]; then done_now+=("$dir 里还有别的文件，留着没删"); else done_now+=("删掉了 $dir"); fi
  say "${done_now[@]/#/- }" "- 接着停掉系统服务 $service，删掉它和用户 $account" ""
  say "如果你是经 hop 登录进来的，这次登录现在会断开，卸载会自己做完。"
  [ -z "$name" ] || say "它在 hop 里的记录还在，请对方执行：ssh hop revoke $name"
  # This login may end with the service, so systemd does the rest. In one line and
  # without a $: systemd 239 cannot read more lines back after daemon-reload.
  # Somebody may have deleted the unit file: then disable does nothing, not even
  # remove the link, and with SELinux stop is denied before a daemon-reload.
  task=hop-dial-uninstall-$$
  systemd-run --quiet --unit="$task" "$(command -v bash)" -c "sleep 1; systemctl daemon-reload; systemctl stop $service; systemctl disable $service; \
rm -f $unit /etc/systemd/system/multi-user.target.wants/$service; systemctl daemon-reload; systemctl reset-failed $service; \
userdel $account || { sleep 2; userdel $account; }; ! getent group $account || groupdel $account" ||
    fail "停不掉系统服务，原因见上面。再执行一次。"
  for _ in {1..20}; do
    sleep 1
    if [ ! -e "$unit" ] && ! getent passwd "$account" >/dev/null && ! getent group "$account" >/dev/null &&
      [ "$(systemctl show -p LoadState --value "$task")" = not-found ]; then
      say "卸载完成。"
      exit 0
    fi
  done
  fail "没有卸载干净，原因见：journalctl -u $task"
}

usage() {
  say "用法，都要用 root 执行：" \
    "  $script -s -- 接入码       接入 hop" \
    "  $script                    修复" \
    "  $script -s -- --check      检查哪里有问题，不做改动" \
    "  $script -s -- --uninstall  卸载"
}

if [ $# -gt 1 ]; then
  usage >&2
  exit 2
fi
case ${1-} in
  '') repair ;;
  --check) check ;;
  --uninstall) uninstall ;;
  -h | --help) usage ;;
  -*)
    usage >&2
    exit 2
    ;;
  *) enroll "$1" ;;
esac
exit
}
