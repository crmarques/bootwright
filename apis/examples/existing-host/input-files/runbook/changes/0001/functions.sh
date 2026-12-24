# The shell functions of the pages. Written by Bootwright, for `bash`.
# The start page loads this file, after it has set ENVIRONMENT and WORK. Below, `<variable>` is a name without `$`.
shopt -u expand_aliases  # `mv` may be `mv -i` in this shell, and would take the lines that you paste
set +o noclobber         # else no file is written a second time

# --- the block of the variables

fail() {
  FAILED=yes
  echo "stop: $*" >&2
  return 1
}

# What loading this file does. One shell belongs to one runbook.
begin() {
  local place pages
  READY='' FAILED='' LOADED=''
  if [ -z "${ENVIRONMENT-}" ] || [ -z "${WORK-}" ]; then fail "set ENVIRONMENT and WORK first" || return; fi
  pages=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || return
  if [ -n "${RUNBOOK-}" ] && [ "$RUNBOOK" != "$ENVIRONMENT $WORK $pages" ]; then
    fail "this shell belongs to another runbook ($RUNBOOK): open a new one" || return
  fi
  set +a  # no program gets a variable of a runbook
  umask 077
  declare -g +x PAGES=$pages HERE='' ANSWER='' PRIVATE=${PRIVATE-}
  declare -gA SOURCE KEPT BINARY FOUND
  if ! { mkdir -p -- "$WORK/values" "$WORK/locks" && chmod 0700 -- "$WORK"; }; then fail "no private folder $WORK" || return; fi
  # Files with a secret are in memory, and go when this shell ends.
  if [[ $PRIVATE != */runbook.* || ! -O $PRIVATE ]]; then
    PRIVATE=''
    for place in "${XDG_RUNTIME_DIR-}" /dev/shm; do
      if [ -n "$place" ] && PRIVATE=$(mktemp -d -- "$place/runbook.XXXXXXXX" 2> /dev/null); then break; fi
    done
    [ -n "$PRIVATE" ] || fail "there is no folder in memory for the secrets" || return
  fi
  wipe_at_the_end
  declare -g +x RUNBOOK="$ENVIRONMENT $WORK $pages" LOADED=yes
}

wipe_private_files() { [[ ${PRIVATE-} != */runbook.* ]] || rm -rf -- "$PRIVATE"; }

# What the shell had to do at its end already, it still does.
wipe_at_the_end() {
  local former
  former=$(trap -p EXIT)
  [[ $former != *wipe_private_files* ]] || return 0
  eval "former=($former)"  # trap -- '<command>' EXIT
  # shellcheck disable=SC2064  # it must be put in now
  trap "wipe_private_files${former[2]:+; ${former[2]}}" EXIT
}

# secret <variable> <command>...   what the command prints. Each block that uses it reads it again.
secret() {
  SOURCE[$1]=$(printf '%q ' "${@:2}")
  unset -v "$1"
  read_again "$1" || fail "no value for $1"
}

# made <variable> <command>...   the same for a secret that a page makes: before that, it has no value.
#                                With @<variable> it is no text, and the variable is the path of a private file.
made() {
  local name=${1#@} status=0
  [ -n "${SOURCE[$name]-}" ] || unset -v "$name"  # one that a page made and could not store stays
  SOURCE[$name]=$(printf '%q ' "${@:2}")
  [ "$1" = "$name" ] || BINARY[$name]=yes
  read_again "$name" || status=$?
  [ "$status" -ne 2 ] || fail "nobody can say whether $name has a value"
}

# read_again <variable>          0: it has the value of now. 1: nobody gave it one yet. 2: no answer.
read_again() {
  local got path=$PRIVATE/made-$1 command=()
  [ -w "$PRIVATE" ] || return 2
  eval "command=(${SOURCE[$1]})"
  if [ -n "${BINARY[$1]-}" ]; then
    rm -f -- "$path"
    command+=(--output-file "$path")
  fi
  if got=$("${command[@]}" 2> "$PRIVATE/error"); then
    [ -z "${BINARY[$1]-}" ] || got=$path
    [ -n "$got" ] || return 2
    declare -g +x "$1=$got"
    KEPT[$1]=yes
  elif grep --quiet --fixed-strings secrets.value-missing "$PRIVATE/error"; then
    [ -z "${KEPT[$1]-}" ] || unset -v "$1" "KEPT[$1]"  # somebody took it away since
    return 1
  else
    cat -- "$PRIVATE/error" >&2
    return 2
  fi
}

# load <variable>...             what pages find and save. What this shell had under such a name does not count.
load() {
  local name
  for name; do
    [ -n "${SOURCE[$name]-}" ] || unset -v "$name"
    FOUND[$name]=yes
    given "$name" || true
  done
}

# new_pass                       the id of this pass, in PASS. It stays until everything is built.
new_pass() {
  unset -v PASS
  given PASS || { take PASS openssl rand -hex 16 && PASS=op-$PASS && keep PASS; } || fail "no id for this pass"
}

# machine <name> <user> <address> <port> <variable of its key> <variable of its host key>   how `on` reaches it
machine() {
  local name=$1 user=$2 address=$3 port=$4 key=$5 trusted=$6 line known
  # `ssh` reads these from a file, where some characters have a meaning.
  [[ $user =~ ^[A-Za-z0-9_][A-Za-z0-9._@+-]*$ ]] || fail "$name: ssh cannot take this account" || return
  [[ $address =~ ^[A-Za-z0-9:][A-Za-z0-9.:-]*$ && $port =~ ^[0-9]+$ ]] || fail "$name: ssh cannot take this address" || return
  known=''
  if [ -n "${!trusted-}" ]; then
    while read -r line; do
      [[ $line =~ ^[a-z0-9@.-]+\ [A-Za-z0-9+/=]+$ ]] || fail "$name: this is no host key" || return
      known+="$name $line"$'\n'
    done <<< "${!trusted}"
  fi
  mkdir -p -- "$PRIVATE/ssh" || fail "$name: no private folder" || return
  cat > "$PRIVATE/ssh/$name" <<END || fail "$name: no private folder" || return
Host $name
  HostName $address
  Port $port
  HostKeyAlias $name
  User $user
  IdentityFile "$(as_file "$key")"
  IdentitiesOnly yes
  UserKnownHostsFile "$PRIVATE/ssh/$name.known"
  GlobalKnownHostsFile none
  StrictHostKeyChecking yes
  BatchMode yes
END
  printf %s "$known" > "$PRIVATE/ssh/$name.known" || fail "$name: no private folder"
}

# ready                          says so when each line of the block worked
ready() {
  READY=''
  if [ "${LOADED-}" != yes ]; then
    echo "stop: functions.sh is not loaded. Go to the folder of this page first" >&2
  elif [ -n "$FAILED" ]; then
    echo "stop: correct what the lines above say, and paste the block again" >&2
  elif [[ ! ${OWNER-} =~ ^ctx-[0-9a-f]{32}$ ]]; then
    echo "missing: OWNER. Is $ENVIRONMENT the current context?" >&2
  else
    READY=yes
  fi
  LOADED=''
  [ "$READY" = yes ] && echo ready
}

# --- values

# page <page> <variable>...      begin a block: go to the folder for the files that the commands of this page make, and
#                                see that each variable has a value, the one of now
page() {
  local lock name
  [ "${READY-}" = yes ] || { echo 'stop: first paste the block of the start page. It must print "ready"' >&2; return 1; }
  [ "$RUNBOOK" = "$ENVIRONMENT $WORK $PAGES" ] || { echo "stop: this shell belongs to another runbook ($RUNBOOK): open a new one" >&2; return 1; }
  [ -w "$PRIVATE" ] || { echo "stop: the folder for the private files is gone: open a new shell" >&2; return 1; }
  HERE=$PAGES/$1
  mkdir -p -- "$WORK/files/${1#build/}" && cd -- "$WORK/files/${1#build/}" || return
  # Two shells on one page could make a thing twice. The lock goes with the next page, or with the shell.
  lock=$WORK/locks/${1//\//-}
  if [ "${LOCKED-}" != "$lock" ]; then
    for name in "${!SOURCE[@]}"; do
      [ -z "${!name-}" ] || [ -n "${KEPT[$name]-}" ] || { echo "stop: only this shell has $name. End the page ${LOCKED##*/} first: paste its block again" >&2; return 1; }
    done
    [ -z "${LOCKED-}" ] || exec {LOCK}>&-
    LOCKED=''
    exec {LOCK}> "$lock" || return
    flock --nonblock "$LOCK" || { exec {LOCK}>&-; echo "stop: another shell follows this page, or a program that it started still runs. Go on there, or end it: fuser -v $lock" >&2; return 1; }
    LOCKED=$lock
  fi
  shift
  fresh "$@"
}

# fresh <variable>...            each one has a value: the one that the keyring or the saved file has now, or one of this shell
fresh() {
  local name status  # 1: no value yet
  for name; do
    status=1
    if [ -n "${SOURCE[$name]-}" ]; then
      status=0
      read_again "$name" || status=$?
    fi
    if [ "$status" -eq 1 ]; then
      if [ -n "${FOUND[$name]-}" ]; then
        given "$name" && status=0
      elif [ -z "${SOURCE[$name]-}" ] && [ -n "${!name-}" ]; then
        status=0
      fi
    fi
    [ "$status" -eq 0 ] || { echo "missing: $name" >&2; return 1; }
  done
}

# need <variable>...             each one has a value
need() {
  local name
  for name; do
    [ -n "${!name-}" ] || { echo "missing: $name" >&2; return 1; }
  done
}

# given <variable>               it has a value: a saved one, also of another shell, or one of this shell
given() {
  [ ! -f "$WORK/values/$1" ] || printf -v "$1" %s "$(cat -- "$WORK/values/$1")"
  [ -n "${!1-}" ]
}

# save <variable>                keep what a page found and is no secret. The newest one counts.
save() {
  need "$1" && printf %s "${!1}" > "$WORK/values/.$1.$BASHPID" && mv -f -T -- "$WORK/values/.$1.$BASHPID" "$WORK/values/$1"
}

# keep <variable>                keep what a page made and is no secret. The first one counts, also one of another shell.
keep() {
  need "$1" && printf %s "${!1}" > "$WORK/values/.$1.$BASHPID" || return
  ln -T -- "$WORK/values/.$1.$BASHPID" "$WORK/values/$1" 2> /dev/null
  rm -f -- "$WORK/values/.$1.$BASHPID"
  [ -f "$WORK/values/$1" ] && given "$1"
}

# absent <variable>              Bootwright does not have this secret yet. Without an answer it has no value, and is not absent.
absent() {
  local status=0
  read_again "$1" || status=$?
  [ "$status" -ne 2 ] || unset -v "$1"
  [ "$status" -eq 1 ]
}

# store <--name|--of> <object> <part>=<variable>...   give a secret that a page made to Bootwright.
#                                With <part>=@<variable>, the variable is the path of a file.
store() {
  local options=("$1" "$2") one name path names=(); shift 2
  for one; do
    name=${one#*=} name=${name#@}
    need "$name" || return
    path=${!name}
    [[ ${one#*=} == @* ]] || path=$(raw "$name") || return
    options+=(--part "${one%%=*}" --from-file "$path")
    names+=("$name")
  done
  bootwright secret set --context "$ENVIRONMENT" "${options[@]}" || return
  for name in "${names[@]}"; do KEPT[$name]=yes; done
}

# take <variable> <command>...   set it to what the command prints. When it fails or prints nothing, the variable stays.
take() {
  local got name=$1; shift
  got=$(try "$@") || return
  [ -n "$got" ] || { echo "stop: this printed nothing: $1" >&2; return 126; }
  declare -g +x "$name=$got"
  unset -v "KEPT[$name]"  # the keyring does not have this one
}

# --- what a command gets

private() {
  if printf %s "$2" 2> /dev/null > "$1"; then printf %s "$1"; else unwritten "$1"; fi
}

# The path that a command gets instead of a private file. It leads nowhere, and `try` knows it.
unwritten() {
  echo "stop: no private file ${1##*/}" >&2
  printf /dev/null/unwritten
  return 1
}

# as_file <variable>             the path of a private file with the value and a line end
as_file() { private "$PRIVATE/file-$1" "${!1-}"$'\n'; }

# raw <variable>                 the same without it. Only a text of several lines, such as a key, ends with a line end.
raw() {
  if [[ ${!1-} == *$'\n'* ]]; then as_file "$1"; else private "$PRIVATE/raw-$1" "${!1-}"; fi
}

# encode <json|base64> <variable>
encode() {
  case $1 in
    base64) printf %s "${!2-}" | base64 --wrap=0 ;;
    json) printf %s "${!2-}" | jq --raw-input --slurp . ;;
  esac
}

# fill <file>                    the path of a private copy of a file beside the page, in which each
#                                @@VARIABLE@@ has its value. @@json:VARIABLE@@ and @@base64:VARIABLE@@ encode it.
fill() {
  local rest text='' mark how name value
  rest=$(cat -- "$HERE/$1" && echo x) || { unwritten "$1"; return; }
  rest=${rest%x}  # so that the shell keeps each line end
  while [[ $rest =~ @@((base64|json):)?([A-Z][A-Z0-9_]*)@@ ]]; do
    mark=${BASH_REMATCH[0]} how=${BASH_REMATCH[2]} name=${BASH_REMATCH[3]}
    need "$name" || { unwritten "$1"; return; }
    value=${!name}
    [ -z "$how" ] || value=$(encode "$how" "$name") || { unwritten "$1"; return; }
    text+=${rest%%"$mark"*}$value
    rest=${rest#*"$mark"}
  done
  private "$PRIVATE/fill-${1##*/}" "$text$rest"
}

# feed <file> <command>...       run it with this file as its input, from the beginning each time
feed() {
  [ -f "$1" ] || { echo "stop: no file $1" >&2; return 126; }
  "${@:2}" < "$1"
}

# --- commands

# on <machine> <command>...      run the command as root on that machine. 255: nobody can reach it, or become root there.
#                                127: it does not have this program.
on() {
  local machine=$1 words='' word quiet=(); shift
  [ -s "$PRIVATE/ssh/$machine.known" ] || { echo "no trusted host key of the machine: $machine" >&2; return 255; }
  [ -t 0 ] && quiet=(-n)  # else it would read the lines that you paste after this one
  for word; do words+=" '${word//\'/\'\\\'\'}'"; done
  # The machine reads this. `sudo` itself ends with 1 when it finds no program, and `sh` with 127.
  # shellcheck disable=SC2016
  ssh -F "$PRIVATE/ssh/$machine" "${quiet[@]}" -- "$machine" \
    'root=; [ "$(id -u)" = 0 ] || { sudo -n sh -c : < /dev/null || exit 255; root="sudo -n --"; }; exec $root sh -c '\''exec "$@"'\'' sh'"$words"
}

# host_key <address> <port>      the key that a machine shows now. Nobody has compared it yet.
host_key() { ssh-keyscan -t ed25519 -p "$2" "$1" | sed -n '/^#/d; s/^[^ ]* //p'; }

# try <command>...               run it, but not without one of its files. Always in `$( )`: there, Ctrl-C ends the whole block, also
#                                when the command makes something else of it.
try() {
  [[ $* != */dev/null/unwritten* ]] || return 126
  "$@"
}

# A command that ended with one of these codes, such as 3,4, said `no`. Any other one gave no answer.
is_no() { [[ ",$2," == *",$1,"* ]] || { echo "stop: no answer ($1)" >&2; return 1; }; }

# answer <codes> <command>...    ANSWER is `yes` when it succeeds, and `no` when it ends with one of these codes. Else it fails.
#                                With `empty` for the codes, it always has to succeed, and says `no` when it prints nothing.
answer() {
  local codes=$1 status=0 said; shift
  ANSWER=''
  if [ "$codes" = empty ]; then
    said=$(try "$@") || { is_no "$?" none; return; }
    [ -z "$said" ] || { ANSWER=yes; return; }
  else
    said=$(try "$@" 2>&1 > /dev/null) || status=$?
    [ "$status" -ne 0 ] || { ANSWER=yes; return; }
    is_no "$status" "$codes" || { printf '%s\n' "$said" >&2; return 1; }
  fi
  # An account that may not log in, or runs another command, looks like a `no` too.
  if [ "$1" = on ] && [ "$(on "$2" echo here)" != here ]; then echo "stop: no answer of the machine: $2" >&2; return 1; fi
  # shellcheck disable=SC2034  # the pages read it
  ANSWER=no
}

# said_no <codes>                after `||`: whether the command before it said `no`
said_no() { is_no "$?" "$1"; }

# hidden <command>...            `prints` and `matches` do not show what is wrong, because it may hold a secret
hidden() {
  local HIDDEN='(hidden)'
  "$@"
}

# prints <text> <command>...     run it, show what it prints, and fail when that is something else: with 126, which is never a `no`
prints() {
  local said; said=$(try "${@:2}") || return
  [ "$said" = "$1" ] || { printf 'stop: it must print "%s", and it printed "%s"\n' "$1" "${HIDDEN-$said}" >&2; return 126; }
  [ -z "$said" ] || printf '%s\n' "$said"
}

# matches <pattern> <command>... the same for a pattern
matches() {
  local said; said=$(try "${@:2}") || return
  [[ $said =~ $1 ]] || { printf 'stop: what it printed does not fit "%s": "%s"\n' "$1" "${HIDDEN-$said}" >&2; return 126; }
  [ -z "$said" ] || printf '%s\n' "$said"
}

# again <pause> <limit> <command>...   repeat it until it succeeds, and show what the last try printed; both in seconds
again() {
  local pause=$1 end=$((SECONDS + $2)) said status; shift 2
  while true; do
    status=0
    said=$(try "$@") || status=$?
    [ "$status" -ne 0 ] || break
    [ "$SECONDS" -lt "$end" ] || { echo "stop: gave up: $1" >&2; return "$status"; }
    sleep "$pause"
  done
  [ -z "$said" ] || printf '%s\n' "$said"
}

begin
