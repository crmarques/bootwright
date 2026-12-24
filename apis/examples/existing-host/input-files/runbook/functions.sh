# The shell functions of the pages. Written by Bootwright, for `bash`.
# The start page loads this file, after it has set ENVIRONMENT and WORK. Below, `<variable>` is a name without `$`.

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
  declare -gA SOURCE BINARY FOUND
  if ! { mkdir -p -- "$WORK/values" && chmod 0700 -- "$WORK"; }; then fail "no private folder $WORK" || return; fi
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

wipe() { [[ ${PRIVATE-} != */runbook.* ]] || rm -rf -- "$PRIVATE"; }

# What the shell had to do at its end already, it still does.
wipe_at_the_end() {
  local former
  former=$(trap -p EXIT)
  [[ $former != *wipe* ]] || return 0
  eval "former=($former)"  # trap -- '<command>' EXIT
  # shellcheck disable=SC2064  # it must be put in now
  trap "wipe${former[2]:+; ${former[2]}}" EXIT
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
  eval "command=(${SOURCE[$1]})"
  if [ -n "${BINARY[$1]-}" ]; then
    rm -f -- "$path"
    command+=(--output-file "$path")
  fi
  if got=$("${command[@]}" 2> "$PRIVATE/error"); then
    [ -z "${BINARY[$1]-}" ] || got=$path
    [ -n "$got" ] || return 2
    declare -g +x "$1=$got"
  elif grep --quiet --fixed-strings secrets.value-missing "$PRIVATE/error"; then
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
  local name status  # 1: no value yet
  [ "${READY-}" = yes ] || { echo 'stop: first paste the block of the start page. It must print "ready"' >&2; return 1; }
  HERE=$PAGES/$1
  mkdir -p -- "$WORK/files/${1#build/}" && cd -- "$WORK/files/${1#build/}" || return
  shift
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
  need "$1" && printf %s "${!1}" > "$WORK/values/.$1.$BASHPID" && mv -T -- "$WORK/values/.$1.$BASHPID" "$WORK/values/$1"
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
  local options=("$1" "$2") one name path; shift 2
  for one; do
    name=${one#*=} name=${name#@}
    need "$name" || return
    path=${!name}
    [[ ${one#*=} == @* ]] || path=$(raw "$name") || return
    options+=(--part "${one%%=*}" --from-file "$path")
  done
  bootwright secret set --context "$ENVIRONMENT" "${options[@]}"
}

# take <variable> <command>...   set it to what the command prints. When it fails or prints nothing, the variable stays.
take() {
  local got name=$1; shift
  got=$(try "$@") || return
  [ -n "$got" ] || { echo "stop: this printed nothing: $1" >&2; return 126; }
  declare -g +x "$name=$got"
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
on() {
  local machine=$1 words='' word quiet=(); shift
  [ -s "$PRIVATE/ssh/$machine.known" ] || { echo "no trusted host key of the machine: $machine" >&2; return 255; }
  [ -t 0 ] && quiet=(-n)  # else it would read the lines that you paste after this one
  for word; do words+=" '${word//\'/\'\\\'\'}'"; done
  # shellcheck disable=SC2016  # the machine reads it
  ssh -F "$PRIVATE/ssh/$machine" "${quiet[@]}" -- "$machine" \
    'root=; [ "$(id -u)" = 0 ] || { sudo -n true || exit 255; root="sudo -n --"; }; exec $root'"$words"
}

# try <command>...               run it, but not without one of its files
try() {
  [[ " $* " != *" /dev/null/unwritten"* ]] || return 126
  "$@"
}

# Whether a command that ended like this ran and gave an answer. One that is missing, that a signal ended or that reached
# nobody gave none.
settled() { (($1 < 126 || $1 == 128 || ($1 > 192 && $1 < 255))) || { echo "stop: no answer ($1)" >&2; return 1; }; }

# answer <command>...            ANSWER is `yes` when it succeeds, else `no`. Fails when there is no answer.
answer() {
  local status=0
  ANSWER=''
  try "$@" > /dev/null 2> "$PRIVATE/error" || status=$?
  settled "$status" || { cat -- "$PRIVATE/error" >&2; return 1; }
  # shellcheck disable=SC2034  # the pages read it
  if [ "$status" -eq 0 ]; then ANSWER=yes; else ANSWER=no; fi
}

# said_no                        after `||`: the command before it gave an answer, and this was `no`
said_no() { settled "$?"; }

# prints <text> <command>...     run it, show what it prints, and fail when that is something else
prints() {
  local said; said=$(try "${@:2}") || return
  [ "$said" = "$1" ] || { printf 'stop: it must print "%s", and it printed "%s"\n' "$1" "$said" >&2; return 1; }
  [ -z "$said" ] || printf '%s\n' "$said"
}

# matches <pattern> <command>... the same for a pattern
matches() {
  local said; said=$(try "${@:2}") || return
  [[ $said =~ $1 ]] || { printf 'stop: what it printed does not fit "%s": "%s"\n' "$1" "$said" >&2; return 1; }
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
