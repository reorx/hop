#!/bin/bash
# 把这台机器接入 hop，让对方能用 ssh 登录。由 hop 生成：
#
#   bash -s -- 接入码       接入
#   bash -s                 修复：重写保持连接的服务或程序，让登录公钥和 hop 现在的名单一致
#   bash -s -- --check      体检，只读
#   bash -s -- --uninstall  卸载，只删除本脚本装的东西
#
# 用 root 执行，机器上又有 systemd 时，它装的是系统服务：
#   /etc/hop/                              这台机器自己的密钥、hop 的主机密钥、安装记录
#   用户 hop-dial                          用来连接 hop，不能登录
#   /etc/systemd/system/hop-dial.service   用系统自带的 ssh 保持连接
#   登录用户的 authorized_keys             加上能登录的人的公钥，行尾是 hop:人名
#
# 用普通用户执行，或者机器上没有 systemd 时，它都装在执行者自己的家目录里，不需要 root，
# 以后也只能以这个用户登录：
#   ~/.config/hop/                         和 /etc/hop/ 一样，再加上保持连接的程序 dial
#   ~/.config/systemd/user/hop-dial.service   这个用户自己的服务，开机时启动 dial
#   crontab 里的两行                       用不了自己的服务时，由定时任务启动 dial
#   ~/.ssh/authorized_keys                 同上
#
# Everything is inside braces, so bash runs nothing before it has read all of it.
#
# "a && b || fail" means here what it says: fail unless both work. And some functions
# are only called by the traps.
# shellcheck disable=SC2015,SC2329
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

say() { printf '%s\n' "$@"; }
fail() {
  printf '%s\n' "$@" >&2
  exit 1
}
has() { command -v "$1" >/dev/null 2>&1; }

account=hop-dial
service=hop-dial.service
script="curl -fsSL $site/install.sh | bash"
me=$(id -un 2>/dev/null) || me=$(id -u)
admin= # who can change the machine, if that is somebody else
[ "$(id -u)" = 0 ] || admin=请机器的管理员

at_home= # set if everything goes into the home directory of whoever runs this
if [ "$(id -u)" = 0 ] && [ -d /run/systemd/system ] && has systemctl && has systemd-run; then
  dir=/etc/hop
  dir_mode=755
  unit=/etc/systemd/system/$service
  temporary=/run # in memory, because a copy of the key is there for a moment
else
  at_home=1
  umask 077
  home=$(getent passwd "$me" 2>/dev/null | cut -d: -f6) # after su, HOME can be somebody else's
  dir=$home/.config/hop
  dir_mode=700
  unit=$home/.config/systemd/user/$service
  temporary=${TMPDIR:-/tmp}
  # These can be somebody else's as well, or missing.
  XDG_RUNTIME_DIR=/run/user/$(id -u)
  export XDG_RUNTIME_DIR
  unset DBUS_SESSION_BUS_ADDRESS
  unset SSH_AUTH_SOCK # asking an agent would only start one
fi
key=$dir/id_ed25519
known_hosts=$dir/known_hosts
dial=$dir/dial   # only in a home directory
state=$dir/state # lines of: name, user, code, created; at home also machine, hostname, startup, linger, crontab

work=
undoing=    # set while leaving means that the machine has to be as it was
stopped=    # by a signal
if_stopped= # what to say then
clean_up() {
  trap '' INT TERM HUP
  take_back_trial
  [ -z "$undoing" ] || undo
  [ -z "$work" ] || rm -rf "${work:?}"
  [ -z "$stopped" ] || [ -z "$if_stopped" ] || say "" "$if_stopped" >&2
}
stop() {
  stopped=1
  exit "$1"
}
trap clean_up EXIT
trap 'stop 129' HUP
trap 'stop 130' INT
trap 'stop 143' TERM

make_work() { [ -n "$work" ] || work=$(mktemp -d "$temporary/hop.XXXXXX") || fail "写不了 $temporary"; }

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

problems=()
reason=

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
  local program needed=(getent useradd userdel runuser timeout sha256sum)
  if ! has ssh || ! has ssh-keygen; then
    problems+=("没有 ssh 和 ssh-keygen 命令。${admin}安装：$(package openssh-client openssh-clients)")
  fi
  if [ -n "$at_home" ]; then
    needed=(ssh-keyscan getent timeout sha256sum flock setsid)
  else
    has sshd || problems+=("没有 sshd，登录要靠它。安装并启动：$(package openssh-server openssh-server)")
  fi
  for program in "${needed[@]}"; do
    has "$program" || problems+=("没有 $program 命令")
  done
}

# greet HOST PORT [SECONDS]: sets greeting to the first line that a server sends, or
# else to why there is none. In the foreground, or else Ctrl-C does not reach it.
greet() {
  # shellcheck disable=SC2016
  greeting=$(timeout --foreground "${3:-10}" bash -c 'exec 3<>"/dev/tcp/$1/$2" && IFS= read -r line <&3 && printf %s "$line"' _ "$1" "$2" 2>&1)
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
  local settings host_key=()
  has sshd || return 1
  [ -z "$at_home" ] || host_key=(-h "$work/trial") # it wants one, and only root can read those of the machine
  settings=$("$(command -v sshd)" -T ${host_key[@]+"${host_key[@]}"} -C "user=$1,host=localhost,addr=127.0.0.1,laddr=127.0.0.1,lport=22" 2>&1)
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
  if [ -n "$at_home" ]; then
    look_at_home
    return
  fi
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

# ---- Logging in to a home directory ----

# An ordinary user cannot read all settings of sshd, so the script finds out by logging
# in, once and with a key that can do nothing else.

read_only= # set by --check, which only looks

look_at_home() {
  local before=${#problems[@]}
  look_for_programs
  if [[ ! $me =~ ^[A-Za-z_][A-Za-z0-9_.-]{0,31}$ ]]; then
    problems+=("hop 不支持 $me 这样的用户名，只支持字母、数字和 _ . -，最长 32 个字符。请换一个用户执行")
  elif [ -z "$home" ] || [ ! -d "$home" ]; then
    problems+=("用户 $me 没有家目录${home:+，$home 不存在}")
  elif [[ $home == *[!A-Za-z0-9_./@+-]* ]]; then
    problems+=("hop 不支持 $home 这样的家目录，路径里只能有字母、数字和 _ . / @ + -")
  elif other_machine || ! can_write "$dir"; then
    problems+=("$reason")
  fi
  [ ${#problems[@]} = "$before" ] || return 0
  if ! locate_keys "$me" "$(sshd_settings "$me")"; then
    problems+=("sshd 不从文件里读公钥（AuthorizedKeysFile none）$beyond_us")
  elif [ ! -s "$key" ] && [ -e /etc/hop ] && grep -qsE "$hop_line" "$keys_file"; then
    problems+=("root 已经把这台机器接入了 hop，而且就是以 $me 登录的。要改成由 $me 自己接入，先用 root 卸载：$script -s -- --uninstall")
  elif [ -n "$read_only" ]; then
    look_for_sshd && can_log_in "$me" || problems+=("$reason")
  elif ! find_own_sshd; then
    problems+=("$reason")
  fi
}

beyond_us="。这要请机器的管理员改 sshd 的设置，hop 绕不过去"
hop_line='[[:space:]]hop:[^[:space:]]+[[:space:]]*$'

machine_id() { cat /etc/machine-id 2>/dev/null; }

# other_machine: whether several machines share the home directory, and the
# installation in it is another one's. Then sets reason.
other_machine() {
  [ -f "$state" ] && [ "$(recall machine)" != "$(machine_id)" ] || return 1
  reason="$dir 是在另一台机器（$(recall hostname)）上接入 hop 时装的。几台机器共用一个家目录时，只能接入其中一台。要换成这一台，先在那台上执行 $script -s -- --uninstall 卸载。如果这台是从那台克隆出来的，删掉 $dir 再执行"
}

# can_write PATH: whether the user can write it, or create it if it is not there. Sets reason.
can_write() {
  local path=$1
  while [ ! -e "$path" ]; do
    path=${path%/*}
    path=${path:-/}
  done
  if [ -w "$path" ] && { [ "$path" = "$1" ] || [ -d "$path" ]; }; then return 0; fi
  reason="$me 写不了 $path，它属于用户 $(stat -L -c %U "$path")"
  return 1
}

trial_file= # authorized_keys, while the trial key can be in it
trial_size=0
trial_text=
trial_made=()

# add_trial: lets the trial key in. Whatever ends the script, clean_up takes it out again.
add_trial() {
  local folder
  if ! can_write "$keys_file"; then
    case $keys_file in "$home"/*) ;; *) reason="sshd 从 $keys_file 读取 $me 的登录公钥，$me 改不了它$beyond_us" ;; esac
    return 1
  fi
  reason="写不了 $keys_file"
  trial_size=0
  trial_text=
  trial_file=$(readlink -f "$keys_file") || trial_file=$keys_file
  folder=${trial_file%/*}
  if [ ! -d "$folder" ]; then
    trial_made=("$folder")
    mkdir "$folder" || return 1
  fi
  if [ ! -e "$trial_file" ]; then
    trial_made=("$trial_file" ${trial_made[@]+"${trial_made[@]}"})
    : >"$trial_file" || return 1
  fi
  ! has restorecon || restorecon "$folder" "$trial_file" 2>/dev/null
  drop_trial_lines
  trial_size=$(stat -c %s "$trial_file")
  trial_text="restrict,command=\"echo hop-trial-ok\" $(cat "$work/trial.pub")"$'\n'
  [ -z "$(tail -c 1 "$trial_file")" ] || trial_text=$'\n'$trial_text
  printf %s "$trial_text" >>"$trial_file"
}

# Cutting off the end leaves no moment at which the other keys are not there.
take_back_trial() {
  local path
  [ -n "$trial_file" ] || return 0
  if [ "$(stat -c %s "$trial_file" 2>/dev/null)" = $((trial_size + ${#trial_text})) ] &&
    [ "$(tail -c ${#trial_text} "$trial_file" && echo .)" = "$trial_text." ]; then
    truncate -s "$trial_size" "$trial_file"
  else # somebody else has written to it meanwhile
    drop_trial_lines
  fi
  for path in ${trial_made[@]+"${trial_made[@]}"}; do
    if [ -d "$path" ]; then rmdir "$path" 2>/dev/null; elif [ ! -s "$path" ]; then rm -f "$path"; fi
  done
  trial_file=
  trial_made=()
}

# drop_trial_lines: also what is left of a script that was killed.
drop_trial_lines() {
  local temp
  grep -qs '[[:space:]]hop-trial$' "$trial_file" || return 0
  temp=$(mktemp "$trial_file.XXXXXX") && cp -p "$trial_file" "$temp" || return 1
  grep -v '[[:space:]]hop-trial$' "$trial_file" >"$temp"
  mv -f "$temp" "$trial_file"
}

# likely_sshds, listening: lines of HOST PORT.
likely_sshds() {
  local address port
  address=$(dialed "$dial")
  if [ -n "$address" ]; then
    port=${address##*:}
    address=${address%:*}
    address=${address#[}
    say "${address%]} $port"
  fi
  read -r _ _ address port <<<"${SSH_CONNECTION-}" # how the user has come here
  [ -z "$port" ] || say "127.0.0.1 $port" "$address $port"
  say "127.0.0.1 22"
}
listening() {
  local address host
  while read -r _ _ _ address _; do
    [[ $address =~ :[0-9]+$ ]] || continue
    host=${address%:*}
    host=${host#[}
    host=${host%]}
    case $host in
      '*' | 0.0.0.0) say "127.0.0.1 ${address##*:}" ;;
      ::) say "127.0.0.1 ${address##*:}" "::1 ${address##*:}" ;;
      *%*) ;;
      *) say "$host ${address##*:}" ;;
    esac
  done <<<"$(ss -ltn 2>/dev/null)"
}

# other_sshds: those of listening where an SSH server answers. All are asked at the
# same time, because most others say nothing.
other_sshds() {
  local host port count=0 number
  while read -r host port; do
    [ -n "$port" ] || continue
    count=$((count + 1))
    (! greet "$host" "$port" 3 || say "$host $port" >"$work/sshd-$count") &
  done <<<"$(listening | sort -u | head -n 200)"
  wait
  for ((number = 1; number <= count; number++)); do cat "$work/sshd-$number" 2>/dev/null; done
}

# look_for_sshd: whether any SSH server answers, without logging in.
look_for_sshd() {
  local host port
  while read -r host port; do
    ! greet "$host" "$port" && [[ $greeting != *'Not allowed at this time'* ]] || return 0
  done <<<"$(likely_sshds)"
  [ -z "$(other_sshds)" ] || return 0
  no_sshd
  return 1
}
no_sshd() { reason="找不到这台机器的登录服务 sshd，试过 127.0.0.1 的 22 端口，和这台机器上其他在监听的端口。${admin}装好并启动它"; }

# find_own_sshd: sets sshd_target to where the user gets in with a public key and
# sshd_keys to the host keys there. Else sets reason.
find_own_sshd() {
  local host port tried='' refusal='' busy=''
  sshd_target=
  sshd_keys=
  asks_for_more=
  add_trial || {
    take_back_trial
    return 1
  }
  while read -r host port; do
    # Not even at another address: that can change, and 127.0.0.1 does not.
    if try_login "$host" "$port" || [ -n "$busy" ]; then break; fi
  done <<<"$(likely_sshds)"
  if [ -z "$sshd_target$busy" ]; then
    while read -r host port; do
      if [ -n "$port" ] && try_login "$host" "$port"; then break; fi
    done <<<"$(other_sshds)"
  fi
  take_back_trial
  [ -z "$sshd_target" ] || return 0
  if [ -n "$busy" ]; then
    reason="这台机器的登录服务 sshd 暂时拒绝所有登录，因为短时间内有太多连接没有登录成功。这是它自带的保护，过几分钟会自己恢复，最长 10 分钟"
  elif [ -z "$refusal" ]; then
    no_sshd
  elif ! can_log_in "$me"; then
    case $reason in sshd*) reason+=$beyond_us ;; esac
  else
    reason="sshd 不让 $me 用公钥登录。是哪条设置不允许，要请机器的管理员查看，hop 绕不过去。sshd 的原话：$refusal"
  fi
  return 1
}

# try_login HOST PORT, for find_own_sshd. A server that lets the key in is this
# machine's sshd. Others can be on it too, such as one for source code.
try_login() {
  local host=$1 keys said
  # As few connections as possible: a new sshd counts those that do not log in.
  keys=$(ssh-keyscan -t rsa,ecdsa,ed25519 -T 10 -p "$2" "$1" 2>/dev/null | grep -v '^#' | sort)
  if [ -z "$keys" ]; then
    ! turned_away "$1" "$2" || busy=1
    return 1
  fi
  # The same sshd says the same at another address.
  [[ $tried != *"$(cut -d' ' -f3 <<<"$keys")"* ]] || return 1
  tried+=$(cut -d' ' -f3 <<<"$keys")$'\n'
  say "$keys" >"$work/sshd_hosts"
  said=$(timeout --foreground 60 ssh -F /dev/null -T -i "$work/trial" -p "$2" \
    -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes -o StrictHostKeyChecking=yes \
    -o UserKnownHostsFile="$work/sshd_hosts" -o GlobalKnownHostsFile=/dev/null \
    -o ConnectTimeout=15 -o LogLevel=VERBOSE "$me@$1" </dev/null 2>"$work/trial.log")
  if grep -q 'partial success' "$work/trial.log"; then
    asks_for_more=1
  elif [[ $said != *hop-trial-ok* ]]; then
    if grep -q '^Authenticated to ' "$work/trial.log"; then said="登录后执行不了命令"; else said=$(tail -n 1 "$work/trial.log" | tr -d '\r'); fi
    refusal=${refusal:-$said}
    case $said in *'Connection '*) ! turned_away "$1" "$2" || busy=1 ;; esac
    return 1
  fi
  case $host in *:*) host="[$host]" ;; esac
  sshd_target=$host:$2
  sshd_keys=$keys
}

# turned_away HOST PORT: whether sshd does not talk to anybody from there for now.
turned_away() { ! greet "$1" "$2" && [[ $greeting == *'Not allowed at this time'* ]]; }

# ---- Talking to hop ----

host_keys() {
  local file type blob
  if [ -n "$at_home" ]; then
    while read -r _ type blob; do say "host-key $type $blob"; done <<<"$sshd_keys"
    return
  fi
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
  install -m 600 "$1" "$work/key" && say "$hop_known_host" >"$work/known_hosts" || fail "写不了 $temporary"
  answer=$(timeout --foreground 60 ssh -F /dev/null -T -i "$work/key" -p "$hop_port" \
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

changed= # whether the service or program has to start again
done_now=() # for the summary
made=()     # directories, for undo

# make_dir PATH: with all that is missing above it.
make_dir() {
  [ ! -d "$1" ] || return 0
  [ -d "${1%/*}" ] || make_dir "${1%/*}" || return 1
  made+=("$1")
  mkdir -m "$dir_mode" "$1"
}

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

# ---- Installing into a home directory ----

dial_text() {
  cat <<EOF
#!/bin/sh
# 让这台机器一直连着 hop，对方才能登录。由 hop 的脚本生成，修复时会重写。
#
#   $dial                在后台运行
#   $dial --foreground   在前台运行，给 systemd、cron 和容器用
export LC_ALL=C
PATH=\$PATH:/usr/sbin:/usr/bin:/sbin:/bin
umask 077
unset SSH_AUTH_SOCK # asking an agent would only start one
cd "$dir" || exit 1

# Several machines can share a home directory, but the key is for one of them.
if [ "\$(cat /etc/machine-id 2>/dev/null)" != "$machine" ]; then
  echo "这是给另一台机器（$hostname）装的，不能在这台机器上运行。" >&2
  exit 78
fi

case "\$*" in
  '')
    if ! flock -n lock true; then
      echo "已经在运行，没有再启动一个。"
      exit 0
    fi
    setsid "$dial" --foreground >/dev/null 2>&1 </dev/null &
    for _ in 1 2 3 4 5; do
      sleep 1
      if ! flock -n lock true; then
        echo "已经在后台启动，正在连接 hop。"
        exit 0
      fi
    done
    echo "启动不了。原因见：$dial --foreground" >&2
    exit 1
    ;;
  --foreground) ;;
  *)
    echo "用法：$dial [--foreground]，加上 --foreground 是在前台运行" >&2
    exit 2
    ;;
esac

# Whoever has the lock is the one that runs. Somebody who only looks at it has it for
# a moment, too. Nothing that is started here may keep it.
exec 9>>lock
if ! flock -n 9 && { sleep 1; ! flock -n 9; }; then
  echo "已经在运行，没有再启动一个。"
  exit 0
fi
echo \$\$ >pid
trap 'kill \$! 2>/dev/null; wait \$!; rm -f pid; exit 0' TERM INT HUP
while :; do
  # Old versions would write the address of hop into known_hosts.
  {{.Dial}} -o CheckHostIP=no 2>log 9>&- &
  wait \$!
  echo "\$(date '+%F %T') 连接断开，10 秒后重新连接" >>log
  sleep 10 9>&- &
  wait \$!
done
EOF
}

# dialed FILE: where the sshd is that the installed program, or service, leads to.
dialed() { sed -n 's/.* -R 22:\([^ ]*\) machine@.*/\1/p' "$1" 2>/dev/null; }

user_unit_text() {
  cat <<EOF
[Unit]
Description=Keeps this machine connected to hop
StartLimitIntervalSec=0

[Service]
ExecStart=%h/.config/hop/dial --foreground
Restart=always
RestartSec=10
RestartPreventExitStatus=78

[Install]
WantedBy=default.target
EOF
}

# running: whether the program does. It holds the lock for as long.
running() { [ -e "$dir/lock" ] && ! flock -n "$dir/lock" true; }

# processes: the program and its ssh, also when one of them has lost the other.
processes() {
  local file line
  say "$dir/" >"$work/pattern" # in a file, or else grep finds itself
  while read -r file; do
    line=$(tr '\0' ' ' 2>/dev/null <"${file:-/dev/null}")
    case $line in *" $dial --foreground "* | *"ssh "*" -i $key "*) printf '%s ' "$(cut -d/ -f3 <<<"$file")" ;; esac
  done <<<"$(find /proc -maxdepth 2 -name cmdline -exec grep -lFaf "$work/pattern" {} + 2>/dev/null)"
}

# later SECONDS COMMAND: when this script has ended, even if that ends the login that
# the script runs in.
later() { setsid sh -c "sleep $1; $2" >/dev/null 2>&1 </dev/null & }

# What starts the program with the machine is the first of these that works:
#
#   service  the user's own systemd, which root has to allow to run without a login
#   cron     two lines in the crontab
#   manual   nothing, so somebody has to do it
startup=
startup_before=
enabled_now=
linger_by_us=
crontab_by_us= # there was none
crontab_changed=
cron_mark=/.config/hop/dial

# choose_startup: sets startup and tries it out, for undo to take back.
choose_startup() {
  startup_before=$(recall startup)
  if can_use_service; then startup=service; elif can_use_cron; then startup=cron; else startup=manual; fi
}

lingers() { [ -e "/var/lib/systemd/linger/$me" ]; }

can_use_service() {
  [ -d /run/systemd/system ] && has systemctl && has loginctl && can_write "$unit" || return 1
  if ! lingers; then
    linger_by_us=1
    # Without a name it is about whoever the login belongs to, who is somebody else after su.
    loginctl --no-ask-password enable-linger "$me" 2>/dev/null || {
      linger_by_us=
      return 1
    }
  fi
  for _ in {1..20}; do
    ! systemctl --user show-environment >/dev/null 2>&1 || return 0
    sleep 0.5
  done
  stop_lingering
  return 1
}
stop_lingering() {
  [ -z "$linger_by_us" ] || loginctl --no-ask-password disable-linger "$me" 2>/dev/null
  linger_by_us=
}

cron_lines() { say "@reboot $dial --foreground >/dev/null 2>&1" "*/5 * * * * $dial --foreground >/dev/null 2>&1"; }

cron_runs() { find /proc -maxdepth 2 -name comm -exec cat {} + 2>/dev/null | grep -qxE 'crond?'; }

# read_crontab: into a file. Only "there is none" is taken for that. Anything else
# could mean that there is one, and writing would replace it.
read_crontab() {
  has_crontab=1
  ! crontab -l >"$work/crontab" 2>"$work/crontab.error" || return 0
  has_crontab=
  : >"$work/crontab"
  grep -qi 'no crontab for' "$work/crontab.error"
}

# write_crontab FILE NONE: removes it if it is empty and NONE is not.
write_crontab() {
  if [ -n "$2" ] && [ ! -s "$1" ]; then crontab -r; else crontab - <"$1"; fi 2>/dev/null
}

can_use_cron() {
  has crontab && cron_runs && read_crontab || return 1
  [ "$(grep -F "$cron_mark" "$work/crontab")" != "$(cron_lines)" ] || return 0
  cp "$work/crontab" "$work/crontab.before"
  { grep -vF "$cron_mark" "$work/crontab.before"; cron_lines; } >"$work/crontab.new"
  [ -n "$has_crontab" ] || crontab_by_us=1
  crontab_changed=1
  ! write_crontab "$work/crontab.new" '' || return 0
  crontab_by_us=
  crontab_changed=
  return 1
}

drop_cron_lines() {
  has crontab && read_crontab || return 1
  grep -qF "$cron_mark" "$work/crontab" || return 0
  grep -vF "$cron_mark" "$work/crontab" >"$work/crontab.new"
  # Without notes, an empty one is more likely to be ours.
  if [ -f "$state" ]; then write_crontab "$work/crontab.new" "$(recall crontab)"; else write_crontab "$work/crontab.new" new; fi
}

undo_startup() {
  stop_lingering
  [ -z "$crontab_changed" ] || write_crontab "$work/crontab.before" "$crontab_by_us"
  crontab_by_us=
  crontab_changed=
}

# install_dial KEY, after choose_startup.
install_dial() {
  local machine hostname wants=${unit%/*}/default.target.wants
  machine=$(machine_id)
  hostname=$(uname -n | tr -cd 'A-Za-z0-9._-')
  if [ "$1" != "$key" ] && ! cmp -s "$1" "$key"; then
    install -m 600 "$1" "$key.new" && mv -f "$key.new" "$key" || fail "写不了 $key。解决后重新执行同一条命令。"
    changed=1
  fi
  put "$known_hosts" 600 "$hop_known_host"
  put "$dial" 700 "$(dial_text)"
  chmod 600 "$key" "$known_hosts" && chmod 700 "$dial"
  if [ "$startup" = service ]; then
    make_dir "$wants" || fail "写不了 $wants。解决后重新执行同一条命令。"
    put "$unit" 600 "$(user_unit_text)"
    systemctl --user daemon-reload
    if ! systemctl --user --quiet is-enabled "$service" 2>/dev/null; then
      systemctl --user --quiet enable "$service" 2>/dev/null ||
        fail "启用不了 $me 自己的服务 $service，原因见：systemctl --user enable $service"
      enabled_now=1
    fi
    [ "$startup_before" != cron ] || drop_cron_lines
  elif [ -e "$unit" ]; then
    drop_unit
    changed=1
  fi
}

drop_unit() {
  systemctl --user --quiet disable "$service" 2>/dev/null
  rm -f "$unit" "${unit%/*}/default.target.wants/$service"
  systemctl --user daemon-reload 2>/dev/null
}

start_dial() {
  local how='' start="systemctl --user stop $service; exec $dial --foreground" old
  case $startup in
    service) how="$me 自己的服务 ${service%.service}" start="systemctl --user restart $service" ;;
    cron) how="$me 的定时任务" ;;
  esac
  old=$(processes)
  if [ -z "$old" ]; then
    if [ "$startup" = service ]; then systemctl --user restart "$service"; else "$dial" >/dev/null; fi ||
      fail "启动不了连接程序，原因见：$dial --foreground"
    done_now+=("启动了连接${how:+，以后开机会自己启动（$how）}")
    return
  fi
  if [ -n "$how" ] && { [ "$startup" != "$startup_before" ] || [ -n "$enabled_now$linger_by_us$crontab_changed" ]; }; then
    done_now+=("设好了开机自启（$how）")
  fi
  if [ -n "$changed" ] || ! running; then
    later 2 "kill $old; $start"
    done_now+=("连接会在 2 秒后重启。经 hop 的登录会断开，约 10 秒后可以重新登录")
  fi
}

# ends_programs: whether this machine ends what people have started when they log out.
ends_programs() {
  [ -d /run/systemd/system ] && [ "$(loginctl show-session --property=KillUserProcesses --value 2>/dev/null)" = yes ]
}

# tell_the_rest: what to know from now on, if there is something.
tell_the_rest() {
  local why="这台机器设不了开机自启。机器重启后"
  if [ -n "$asks_for_more" ]; then
    say "" "注意：这台机器的登录服务用了公钥之后还要输密码或验证码，对方经 hop 登录时也要输。"
  fi
  if [ "$startup" = cron ] && ends_programs; then
    say "" "注意：$me 退出登录时，这台机器会结束 $me 的所有程序，连接也会断开。5 分钟内定时任务会重新启动它。"
  elif [ "$startup" = manual ]; then
    ! ends_programs || why="$me 退出登录时，这台机器会结束 $me 的所有程序，连接也会断开，而且设不了开机自启。所以只有 $me 登录着的时候才能连上。断开之后"
    say "" "注意：$why，要用 $me 登录上来执行一次：" "" "  ~/.config/hop/dial"
  fi
}

# ---- Login keys ----

# sync_keys FILE LINE…: makes the lines of hop in an authorized_keys file exactly
# these and says what it did. It runs as the user whose file it is. Other lines
# stay as they are, and a key that is there already is not added again.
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
  local user=$1 as=$1 path sync=(sync_keys)
  shift
  if [ -z "$at_home" ]; then
    case $keys_file in "$home"/*) ;; *) as=root ;; esac
    sync=(runuser -u "$as" -- bash -c "$(declare -f sync_keys); sync_keys \"\$@\"" _)
  fi
  key_changes=$(cd / && "${sync[@]}" "$keys_file" "$@" 2>&1) || {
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
  locate_keys "$1" "$(sshd_settings "$1")" || return 0
  set_keys "$1" || return 1
  [ -z "$(people removed)" ] || done_now+=("从 $1 的登录公钥里删掉了 $(people removed)")
  remove_created "$(recall created)"
}

# remove_created PATHS: what the script has made, unless there is something in it.
remove_created() {
  local path
  while read -r path; do
    case $path in
      '') ;;
      "$keys_file") [ -s "$path" ] || rm -f "$path" ;;
      *) rmdir "$path" 2>/dev/null ;;
    esac
  done <<<"$(sort -r <<<"$1")"
  return 0
}

# finish NAME USER CODE LINE…: the login keys and the notes, after install_service or
# install_dial.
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
  [ -z "$at_home" ] || created+=(${made[@]+"${made[@]}"})
  text="name $name"$'\n'"user $user"$'\n'"code $code"
  for path in ${created[@]+"${created[@]}"}; do text+=$'\n'"created $path"; done
  if [ -n "$at_home" ]; then
    text+=$'\n'"machine $(machine_id)"$'\n'"hostname $(uname -n)"$'\n'"startup $startup"
    if [ -n "$linger_by_us" ] || [ "$(recall linger)" = on ]; then text+=$'\n'"linger on"; fi
    if [ "$startup" = cron ] && { [ -n "$crontab_by_us" ] || [ "$(recall crontab)" = new ]; }; then text+=$'\n'"crontab new"; fi
  fi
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

untouched="已经停下，没有改动这台机器。同一条命令还能用。"

enroll() {
  local code mark name user before line first='' fresh='' keys=()
  code=$(printf %s "$1" | tr -cd '[:alnum:]' | tr '[:lower:]' '[:upper:]')
  [ ${#code} = 8 ] || fail "接入码是 8 个字母和数字，例如 7F3K-92QD，这里收到的是 $1。请核对命令。没有改动这台机器。"
  if_stopped=$untouched
  look_at_machine
  look_at_network
  [ ${#problems[@]} = 0 ] || print_problems "这台机器还不能接入，没有改动任何东西。先解决下面的问题，再执行同一条命令："

  # The key is kept if hop does not answer: it may have used up the code for it.
  # The same command gets the same key back, even after it has worked.
  mark=$(printf %s "$code" | sha256sum | cut -c1-16)
  pending=$dir/pending-$mark
  undoing=1
  while read -r line; do [ -z "$line" ] || made+=("$line"); done <<<"$(cat "$dir/pending-made" 2>/dev/null)"
  make_dir "$dir" || fail "写不了 $dir"
  if [ ! -s "$pending" ]; then
    new_key=1
    if [ -s "$key" ] && [ "$(recall code)" = "$mark" ]; then
      install -m 600 "$key" "$pending"
    else
      fresh=1
      rm -f "$pending.new" "$pending.new.pub"
      ssh-keygen -q -t ed25519 -N '' -C hop -f "$pending.new" && rm -f "$pending.new.pub" && mv -f "$pending.new" "$pending"
    fi || fail "生成不了密钥。没有改动这台机器。"
  fi

  make_work
  {
    say "hostname $(uname -n)" "os $(os_name)" "arch $(uname -m)"
    host_keys
  } >"$work/report"
  if [ -n "$at_home" ]; then
    choose_startup
    say "user $me" "startup $startup" >>"$work/report"
  fi
  register "$code"
  if [ "$said" = 6 ]; then
    ask_person "$(values user "$answer")"
    say "instead-of root" >>"$work/report"
    register "$code"
  fi
  case $said in
    0) ;;
    3)
      new_key=1
      fail "接入码无效、已过期或已用过，请向对方要一条新命令。没有改动这台机器。"
      ;;
    2 | 4 | 5 | 6) fail "hop 没有接受登记：$error。没有改动这台机器。" ;;
    *)
      case $error in *'verification failed'*)
        keep_key=
        fail "$hop_host 的主机密钥和这个脚本里的不一样，可能有人在中间冒充 hop，已经停止。没有改动这台机器。请告诉对方。"
        ;;
      esac
      fail "没有收到 hop 的答复${error:+（$error）}。请重新执行同一条命令，不会算第二次使用。"
      ;;
  esac
  name=$(values name "$answer")
  user=$(values user "$answer")
  if [ -z "$at_home" ] && ! fits "$user"; then
    new_key=1
    keep_key=
    fail "$reason。" \
      "所以没有接入，也没有改动这台机器。先改好上面的问题，或者决定换一个用户登录，然后请对方执行这两条命令，把新的接入命令发给你：" \
      "" \
      "  ssh hop refuse $name" \
      "  ssh hop invite $name --user 用户名"
  fi

  undoing=
  if_stopped="已经停下，还没有装完。重新执行同一条命令就能接着做。"
  before=$(recall name)
  while read -r line; do [ -z "$line" ] || keys+=("$line"); done <<<"$(values key "$answer")"
  if [ -n "$at_home" ]; then
    [ -s "$key" ] || first=1
    [ -n "$fresh" ] || [ "$startup" = "$startup_before" ] || tell_startup
    install_dial "$pending"
    [ -z "$first" ] || done_now=("把连接程序和这台机器的密钥放在了 $dir")
  else
    install_service "$pending"
  fi
  finish "$name" "$user" "$mark" ${keys[@]+"${keys[@]}"}
  find "$dir" -maxdepth 1 -name 'pending-*' -delete
  if [ -n "$at_home" ]; then start_dial; else start_service; fi
  if_stopped=
  [ ${#done_now[@]} = 0 ] || say "做了这些：" "${done_now[@]/#/- }" ""
  say "已经登记，这台机器在 hop 里叫 $name，登录用户是 $user。" \
    "" \
    "核对码：$(values check "$answer")" \
    "" \
    "把核对码发给给你命令的人。确认后会自动连上，不用再操作。"
  if [ -n "$before" ] && [ "$before" != "$name" ]; then
    say "" "它原来叫 $before，那条记录不再有用，请对方执行：ssh hop revoke $before"
  fi
  [ -z "$at_home" ] || tell_the_rest
}

pending=  # the key that hop gets to see
new_key=  # set if it is no good without an answer
keep_key= # set while hop may have registered it

# register CODE: sends the report. Sets said to the exit code of hop.
register() {
  keep_key=1
  if_stopped="已经停下。hop 可能已经收到登记，重新执行同一条命令就能接着做，不会算第二次使用。"
  ask "$pending" "$1" "$work/report"
  said=$?
  case $said in 2 | 3 | 4 | 5 | 6)
    keep_key=
    if_stopped=$untouched
    ;;
  esac
}

# undo: removes what enroll has made so far, or what repair has tried.
undo() {
  local number
  undoing=
  [ -z "$at_home" ] || undo_startup
  [ -n "$pending" ] || return 0
  if [ -n "$keep_key" ]; then
    [ ${#made[@]} = 0 ] || say "${made[@]}" >"$dir/pending-made"
    return
  fi
  [ -z "$new_key" ] || rm -f "$pending" "$pending.new" "$pending.new.pub"
  [ -n "$(find "$dir" -maxdepth 1 -name 'pending-*' ! -name pending-made 2>/dev/null)" ] || rm -f "$dir/pending-made"
  for ((number = ${#made[@]} - 1; number >= 0; number--)); do rmdir "${made[number]}" 2>/dev/null; done
}

# fits USER: whether the machine lets root make this the login user. Sets reason.
fits() {
  if ! can_log_in "$1"; then
    reason="登录不了：$reason"
  elif [ -e "$home/.config/hop/state" ]; then
    reason="$1 已经自己把这台机器接入了 hop，再接入一次的话，两边会互相删掉对方加的登录公钥。要改用 root 接入，先用 $1 执行 $script -s -- --uninstall 卸载"
  else
    return 0
  fi
  return 1
}

# tell_startup: hop only learns it from the first report with a key.
tell_startup() {
  local first_answer=$answer
  say "startup $startup" >"$work/startup"
  ask "$pending" keys "$work/startup"
  answer=$first_answer
}

# ask_person USER: when the invitation is for somebody else. Returns only if it is for
# root and whoever runs this agrees to be the login user instead.
ask_person() {
  local reply
  if ! getent passwd "$1" >/dev/null; then
    fail "这条命令是让对方以 $1 登录这台机器的，但这台机器上没有 $1 这个用户。请对方换一个登录用户，重新生成一条命令。没有改动这台机器。"
  elif [ "$1" != root ] && [ "$me" = root ]; then
    fail "这条命令是让对方以 $1 登录这台机器的。这台机器没有使用 systemd，所以只能由 $1 自己接入，请用 $1 执行同一条命令。没有改动这台机器。"
  elif [ "$1" != root ]; then
    fail "这条命令是让对方以 $1 登录这台机器的，所以要用 $1 执行，但现在执行它的是 $me。请用 $1 执行同一条命令。没有改动这台机器。"
  elif ! { exec 3<>/dev/tty; } 2>/dev/null; then
    fail "这条命令是让对方以 root 登录这台机器的，但现在执行它的是 $me。这里没有终端，问不了你要怎么办，所以没有接入，也没有改动这台机器。" \
      "" \
      "- 要用 $me 接入：请对方重新生成命令，把登录用户填成 $me" \
      "- 有 root 权限：把命令里的 bash 换成 sudo bash 再执行，同一条命令还能用"
  fi
  say "这条命令是让对方以 root 登录这台机器的，但现在执行它的是 $me。" \
    "" \
    "  1  用 $me 接入：对方以后以 $me 登录，不需要 root 权限" \
    "  2  先不接入：有 root 权限的话，把命令里的 bash 换成 sudo bash 再执行" \
    "" >&3
  for _ in 1 2 3; do
    printf '输入 1 或 2：' >&3
    read -r reply <&3 || break
    case $reply in
      1)
        exec 3>&-
        return
        ;;
      2) break ;;
    esac
  done
  fail "" "没有接入，也没有改动这台机器。同一条命令还能用。"
}

not_enrolled() {
  if [ -n "$(find "$dir" -maxdepth 1 -name 'pending-*' 2>/dev/null)" ]; then
    reason="登记还没有完成。请重新执行上次的接入命令。"
  else
    reason="这台机器还没有接入 hop。请向管理 hop 的人要一条接入命令。"
  fi
}

# check_owner: somebody else may have installed it, and only they can do something about it.
check_owner() {
  local user folder owners=''
  [ ! -s "$key" ] || return 0
  if [ -n "$at_home" ] && [ "$me" != root ] && [ -s /etc/hop/state ]; then
    fail "这台机器是用 root 接入 hop 的，要用 root 执行。当前用户能用 sudo 的话，把命令里的 bash 换成 sudo bash 再执行一次。没有改动这台机器。"
  fi
  while IFS=: read -r user _ _ _ _ folder _; do
    [ "$user" != "$me" ] || continue
    # Others can see that it is there, but not what is in it.
    if [ -e "$folder/.config/hop/state" ] || { [ -n "$admin" ] && [ -d "$folder/.config/hop" ]; }; then owners+="、$user"; fi
  done </etc/passwd
  [ -z "$owners" ] || fail "这台机器是用 ${owners#、} 接入 hop 的，要用这个用户执行同一条命令。没有改动这台机器。"
}

repair() {
  local code user line keys=() incomplete=''
  check_owner
  if [ ! -s "$key" ]; then
    not_enrolled
    fail "$reason"
  fi
  look_at_machine
  [ ${#problems[@]} = 0 ] || print_problems "还不能修复，没有改动任何东西。先解决下面的问题："
  if [ -n "$at_home" ]; then
    undoing=1
    choose_startup
    say "startup $startup" >"$work/startup"
    ask "$key" keys "$work/startup"
  else
    ask "$key" keys
  fi
  code=$?
  [ $code != 3 ] || fail "hop 不接受这台机器的密钥，它可能已经被吊销，或者到期了。没有改动任何东西。" \
    "要重新接入，请对方执行 ssh hop invite 名字，把得到的命令发给你。"
  undoing=
  if [ -n "$at_home" ]; then install_dial "$key"; else install_service "$key"; fi
  if [ $code = 0 ]; then
    while read -r line; do [ -z "$line" ] || keys+=("$line"); done <<<"$(values key "$answer")"
    user=$(values user "$answer")
    if [ -z "$at_home" ] && ! can_log_in "$user"; then
      incomplete="登录公钥没有改动，因为登录不了：$reason"
    else
      [ ${#keys[@]} -gt 0 ] || incomplete="hop 给的名单是空的，所以登录公钥没有改动"
      finish "$(values name "$answer")" "$user" "$(recall code)" ${keys[@]+"${keys[@]}"}
    fi
  else
    greet "$hop_host" "$hop_port" && greeting=$error
    incomplete="登录公钥没有改动，因为没能从 $hop_host 的 $hop_port 端口取到名单（$greeting）"
    [ -z "$at_home" ] || finish "$(recall name)" "$me" "$(recall code)"
  fi
  if [ -n "$at_home" ]; then start_dial; else start_service; fi
  if [ ${#done_now[@]} -gt 0 ]; then
    say "修复了：" "${done_now[@]/#/- }"
  elif [ -z "$incomplete" ]; then
    say "没有需要修复的，什么都没改。"
  fi
  if [ -n "$at_home" ] && [ "$startup" = manual ] && [ "$startup_before" != manual ]; then tell_the_rest; fi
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
  local user name code reachable=''
  check_owner
  read_only=1
  if [ ! -s "$key" ]; then
    not_enrolled
    say "$reason"
    look_at_machine
    look_at_network
    [ ${#problems[@]} = 0 ] || print_problems "另外，先解决下面的问题才能接入："
    say "接入需要的条件都满足。"
    [ -z "$at_home" ] || say "只差一样要等接入时才知道：能不能用公钥以 $me 登录。那时会先试一次，不行就停下，不改动这台机器。"
    exit 1
  fi
  if [ -n "$at_home" ] && other_machine; then fail "$reason。"; fi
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

  if [ -n "$at_home" ]; then
    check_own_sshd # first, because hop ends the connection of a machine without one
    check_dial "$reachable" "$code"
    check_startup
  else
    check_service "$reachable" "$code"
    check_sshd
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

check_sshd() {
  local target
  target=$(dialed "$unit")
  if ! find_sshd; then
    bad "$reason"
  elif [ -n "$target" ] && [ "$target" != "$sshd_target" ]; then
    bad "sshd 现在监听 $sshd_target，系统服务里写的是 $target" "修复：$script"
  else
    good "sshd 有响应（$sshd_target）"
  fi
}

check_own_sshd() {
  local host port
  sshd_target=$(dialed "$dial")
  [ -n "$sshd_target" ] || return 0 # there is no program, which has been said already
  port=${sshd_target##*:}
  host=${sshd_target%:*}
  host=${host#[}
  host=${host%]}
  if greet "$host" "$port"; then
    good "sshd 有响应（$sshd_target）"
  elif [[ $greeting == *'Not allowed at this time'* ]]; then
    bad "sshd 暂时拒绝所有经 hop 的登录，因为短时间内有太多连接没有登录成功" "这是它自带的保护，不用处理，过几分钟会自己恢复，最长 10 分钟。"
  else
    bad "sshd 没有响应（$host 的 $port 端口：$greeting）" "先${admin}启动它。它要是换了端口，修复：$script"
  fi
}

# check_service REACHABLE CODE
check_service() {
  local active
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
  explain "$(journalctl -u "$service" -n 10 -o cat --no-pager 2>/dev/null)" "$2" "系统服务 $service " "journalctl -u $service"
}

# explain LOG CODE WHAT RECORDS: why ssh does not stay connected, from its messages.
explain() {
  local line why='' what=$3
  while IFS= read -r line; do
    case $line in
      *'Failed at step EXEC'*) why="启动不了 ssh 命令" ;;
      *'Permission denied (publickey'*) why="hop 没有放行" ;;
      *'verification failed'*) why="hop 的主机密钥和安装时不同" ;;
      *'port forwarding failed'*) why="重复连接" ;;
      ssh:* | *'Connection '* | *'Timeout'*) why="连接断开（$line）" ;;
    esac
  done <<<"$1"
  case $why in
    启动不了*)
      if [ "$(getenforce 2>/dev/null)" = Enforcing ]; then
        bad "${what}启动不了 ssh 命令，被 SELinux 拦住了" "查看被拦的记录：ausearch -m avc -ts recent"
      else
        bad "${what}启动不了 ssh 命令" "查看记录：$4"
      fi
      ;;
    'hop 没有放行')
      if [ "$2" = 0 ]; then
        bad "对方还没有确认这台机器，所以连不上" "请对方执行 ssh hop confirm，核对码在接入时显示过。确认后约 10 秒自动连上。"
      else
        bad "${what}一直在重试，因为 hop 不接受这台机器的密钥"
      fi
      ;;
    重复连接) bad "hop 说已经有另一台机器在用同一把密钥连接" "常见原因是这台机器是克隆出来的。请对方另外生成一条接入命令，在其中一台上执行。" ;;
    *主机密钥*) bad "${what}连不上：$why" "修复：$script" ;;
    *) bad "${what}一直在重试${why:+，$why}" "查看记录：$4" ;;
  esac
}

# check_dial REACHABLE CODE
check_dial() {
  local log
  if [ ! -x "$dial" ]; then
    bad "连接程序 $dial 不见了" "修复：$script"
    return
  fi
  if ! running; then
    if [ "$(recall startup)" = manual ]; then bad "连接程序没有在运行" "启动它：~/.config/hop/dial"; else bad "连接程序没有在运行" "修复：$script"; fi
    return
  fi
  if [ -z "$1" ]; then
    bad "连接程序在运行，但是连不上 hop" "第一处异常解决后，它会自己连上。"
    return
  fi
  log=$(cat "$dir/log" 2>/dev/null)
  if [[ $log != *'连接断开'* ]]; then
    sleep 5 # one that is turned away ends within that time
    log=$(cat "$dir/log" 2>/dev/null)
  fi
  if [[ $log == *'连接断开'* ]]; then
    explain "$log" "$2" "连接程序" "cat ~/.config/hop/log"
  else
    good "连接程序在运行"
  fi
}

check_startup() {
  local wrong="机器重启后不会自己连上"
  case $(recall startup) in
    service)
      if ! lingers; then
        bad "$wrong：$me 自己的服务要等 $me 登录才会启动" "修复：$script"
      elif ! systemctl --user --quiet is-enabled "$service" 2>/dev/null; then
        bad "$wrong：$me 自己的服务 ${service%.service} 没有设成开机启动" "修复：$script"
      else
        good "机器重启后会自己连上（$me 自己的服务 ${service%.service}）"
      fi
      ;;
    cron)
      if ! read_crontab || [ "$(grep -F "$cron_mark" "$work/crontab")" != "$(cron_lines)" ]; then
        bad "$wrong：$me 的 crontab 里没有启动它的两行" "修复：$script"
      elif ! cron_runs; then
        bad "$wrong：定时任务的服务 cron 没有在运行" "${admin}启动它，或者修复，换一种办法开机自启：$script"
      else
        good "机器重启后会自己连上（$me 的定时任务）"
      fi
      ;;
    *) hint "这台机器设不了开机自启。机器重启后，要用 $me 登录上来执行一次：~/.config/hop/dial" ;;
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
  hint "有人连续几次登录失败时，sshd 会暂时拒绝所有经 hop 的登录，最长 10 分钟。多人登录的机器可以${admin}在 /etc/ssh/sshd_config 里加一行 PerSourcePenaltyExemptList $address，再重启 sshd。如果有别的工具把登录端口暴露到外面，就不要加"
}

uninstall_at_home() {
  local name old created had_unit=''
  check_owner
  if other_machine; then fail "$reason。"; fi
  name=$(recall name)
  created=$(recall created)
  old=$(processes)
  locate_keys "$me" "$(sshd_settings "$me")" || keys_file=$home/.ssh/authorized_keys
  if [ ! -e "$dir" ] && [ ! -e "$unit" ] && [ -z "$old" ] && ! grep -qsE "$hop_line" "$keys_file" && ! has_cron_lines; then
    say "$me 在这台机器上没有装过 hop 的东西，没有要删除的。"
    exit 0
  fi
  remove_keys "$me" || fail "$reason。还没有删除其他东西，解决后再执行一次。"
  if has_cron_lines; then
    drop_cron_lines || fail "删不掉 $me 的 crontab 里含有 $cron_mark 的行。执行 crontab -e 删掉它们，再执行一次。"
    done_now+=("从 $me 的 crontab 里删掉了启动连接的两行")
  elif [ "$(recall startup)" = cron ] && ! read_crontab; then
    done_now+=("读不了 $me 的 crontab，里面含有 $cron_mark 的两行没有删。它们不会再启动任何东西")
  fi
  if [ -e "$unit" ] || [ -L "${unit%/*}/default.target.wants/$service" ]; then
    had_unit=1
    drop_unit
    done_now+=("删掉了 $me 自己的服务 ${service%.service}")
  fi
  tidy_lingering "$had_unit"
  remove_installed
  remove_created "$created"
  say "${done_now[@]/#/- }" "- 接着停掉连接" ""
  say "如果你是经 hop 登录进来的，这次登录现在会断开，卸载会自己做完。"
  [ -z "$name" ] || say "它在 hop 里的记录还在，请对方执行：ssh hop revoke $name"
  # This login may end with the connection, so there is nothing to do after that.
  later 1 "systemctl --user stop $service; kill $old"
  for _ in {1..20}; do
    sleep 1
    if [ -z "$(processes)" ]; then
      say "卸载完成。"
      exit 0
    fi
  done
  fail "停不掉连接。这些进程还在运行：$(processes)"
}

has_cron_lines() { has crontab && read_crontab && grep -qF "$cron_mark" "$work/crontab"; }

# tidy_lingering HAD_UNIT: ends it if the script has turned it on, and nothing else has come to need it.
tidy_lingering() {
  if [ ! -f "$state" ]; then
    [ -z "$1" ] || ! lingers || done_now+=("安装记录不见了，不知道 $me 的服务是不是本来就能在没有登录时运行，这一项没有改。不需要的话执行：loginctl disable-linger $me")
  elif [ "$(recall linger)" = on ]; then
    if [ -n "$(find "${unit%/*}" -path '*.wants/*' 2>/dev/null)" ]; then
      done_now+=("$me 还有别的服务要在没有登录时运行，所以 linger 没有关")
    else
      loginctl --no-ask-password disable-linger "$me" 2>/dev/null
    fi
  fi
}

# remove_installed: the files in $dir, but nothing that the script does not know.
remove_installed() {
  find "$dir" -maxdepth 1 \( -name 'id_ed25519*' -o -name 'known_hosts*' -o -name 'state*' -o -name 'pending-*' \) -delete 2>/dev/null
  [ -z "$at_home" ] || find "$dir" -maxdepth 1 \( -name 'dial*' -o -name lock -o -name pid -o -name log \) -delete 2>/dev/null
  rmdir "$dir" 2>/dev/null
  if [ -d "$dir" ]; then done_now+=("$dir 里还有别的文件，留着没删"); else done_now+=("删掉了 $dir"); fi
}

uninstall() {
  if [ -n "$at_home" ]; then uninstall_at_home; fi
  local name user home task
  if [ ! -e "$dir" ] && [ ! -e "$unit" ] && ! getent passwd "$account" >/dev/null; then
    check_owner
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
  remove_installed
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
  say "用法：" \
    "  $script -s -- 接入码       接入 hop" \
    "  $script                    修复" \
    "  $script -s -- --check      检查哪里有问题，不做改动" \
    "  $script -s -- --uninstall  卸载" \
    "" \
    "用 root 接入，会装成系统服务。没有 root 权限也能接入，装在自己的家目录里，对方以后以你的用户登录。" \
    "修复、检查和卸载，要用接入时的那个用户执行。"
}

if [ -n "$at_home" ]; then
  make_work
  ! has ssh-keygen || ssh-keygen -q -t ed25519 -N '' -C hop-trial -f "$work/trial"
fi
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
