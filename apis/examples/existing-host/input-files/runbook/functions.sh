# The shell functions of the pages. Written by Bootwright, for `bash`.
# The start page loads this file, after it has set ENVIRONMENT and WORK.
: "${BASH_VERSION:?the pages need bash}"
: "${ENVIRONMENT:?set the variables of README.md first}" "${WORK:?set the variables of README.md first}"
umask 077
PAGES=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
mkdir -p -- "$WORK"
declare -gA ABSENT SAVED
# Files with a secret are in memory, and are gone when this shell ends.
if [[ ${PRIVATE-} != */runbook.* || ! -d $PRIVATE ]]; then
  PRIVATE=$(mktemp -d -- "${XDG_RUNTIME_DIR:-/dev/shm}/runbook.XXXXXXXX")
  trap 'rm -rf -- "$PRIVATE"' EXIT
fi

# page <page>                    begin a page: go to the folder for the files that its commands make
page() {
  HERE=$PAGES/$1
  mkdir -p -- "$WORK/files/${1#build/}" && cd -- "$WORK/files/${1#build/}" || return
}

# need <variable>...             each one has a value
need() {
  local name
  for name; do
    [ -n "${!name-}" ] || { echo "missing: $name" >&2; return 1; }
  done
}

# save <variable>                keep a value that is no secret for the next shell
save() { need "$1" && printf 'SAVED[%s]=%q\n' "$1" "${!1}" >> "$WORK/values"; }

# load                           read what `save` kept
load() {
  local name
  [ -f "$WORK/values" ] || return 0
  # shellcheck source=/dev/null
  . "$WORK/values" || return
  for name in "${!SAVED[@]}"; do
    [ -n "${!name-}" ] || printf -v "$name" %s "${SAVED[$name]}"
  done
}

# given <variable>...            each one has a value already, for example from an earlier shell
given() { need "$@" 2> "$PRIVATE/error"; }

# made <variable> <option>...    read a secret that a page makes. It stays empty until then.
#                                With @<variable> it is no text, and the variable is the path of a private file.
made() {
  local name=${1#@} value options=("${@:2}")
  unset "ABSENT[$name]"
  printf -v "$name" %s ''
  if [ "$1" != "$name" ]; then
    rm -f -- "$PRIVATE/made-$name"
    options+=(--output-file "$PRIVATE/made-$name")
  fi
  if value=$(bootwright secret reveal --context "$ENVIRONMENT" "${options[@]}" 2> "$PRIVATE/error"); then
    [ "$1" = "$name" ] || value=$PRIVATE/made-$name
    printf -v "$name" %s "$value"
  elif grep --quiet --fixed-strings secrets.value-missing "$PRIVATE/error"; then
    ABSENT[$name]=yes
  else
    cat -- "$PRIVATE/error" >&2
    return 1
  fi
}

# absent <variable>              no page made this secret yet
absent() { [ -n "${ABSENT[$1]-}" ]; }

# store <--name|--of> <object> <part>=<variable>...   give a secret that a page made to Bootwright
#                                With <part>=@<variable>, the variable is the path of a file.
store() {
  local options=("$1" "$2") one name; shift 2
  for one; do
    name=${one#*=} name=${name#@}
    need "$name" || return
    if [[ ${one#*=} == @* ]]; then
      options+=(--part "${one%%=*}" --from-file "${!name}")
    else
      value "$name" > "$PRIVATE/part-$name" || return
      options+=(--part "${one%%=*}" --from-file "$PRIVATE/part-$name")
    fi
  done
  bootwright secret set --context "$ENVIRONMENT" "${options[@]}" || return
  for one; do name=${one#*=}; unset "ABSENT[${name#@}]"; done
}

value() { printf %s "${!1-}"; }

# file <variable>                the path of a private file with the value
file() {
  printf '%s\n' "${!1-}" > "$PRIVATE/$1"
  printf %s "$PRIVATE/$1"
}

# encode <json|base64> <variable>
encode() {
  case $1 in
    base64) value "$2" | base64 --wrap=0 ;;
    json) value "$2" | jq --raw-input --slurp . ;;
  esac
}

# fill <file>                    the path of a private copy of a file beside the page, in which each
#                                @@VARIABLE@@ has its value. @@json:VARIABLE@@ and @@base64:VARIABLE@@ encode it.
fill() {
  local rest text='' mark how name path=$PRIVATE/fill-${1##*/}
  rm -f -- "$path"
  rest=$(cat -- "$HERE/$1" && echo x) || return
  rest=${rest%x}
  while [[ $rest =~ @@((base64|json):)?([A-Z][A-Z0-9_]*)@@ ]]; do
    mark=${BASH_REMATCH[0]} how=${BASH_REMATCH[2]} name=${BASH_REMATCH[3]}
    need "$name" || return
    text+=${rest%%"$mark"*}
    rest=${rest#*"$mark"}
    if [ -n "$how" ]; then mark=$(encode "$how" "$name") || return; else mark=${!name}; fi
    text+=$mark
  done
  printf %s "$text$rest" > "$path" && printf %s "$path"
}

# machine <name> <user> <address> <variable of its key> <variable of its host key>   how `on` reaches it
machine() {
  mkdir -p -- "$PRIVATE/ssh" || return
  value "$5" | sed "s/^/$1 /" > "$PRIVATE/ssh/$1.known"
  cat > "$PRIVATE/ssh/$1" <<END
Host $1
  HostName $3
  HostKeyAlias $1
  User "$2"
  IdentityFile "$(file "$4")"
  IdentitiesOnly yes
  UserKnownHostsFile "$PRIVATE/ssh/$1.known"
  GlobalKnownHostsFile none
  StrictHostKeyChecking yes
  BatchMode yes
END
}

# on <machine> <command>...      run the command as root on that machine
on() {
  local machine=$1 words='' word quiet=(); shift
  [ -s "$PRIVATE/ssh/$machine.known" ] || { echo "no trusted host key of the machine: $machine" >&2; return 255; }
  [ -t 0 ] && quiet=(-n)  # else it would read the lines that you paste after this one
  for word; do words+=" '${word//\'/\'\\\'\'}'"; done
  ssh -F "$PRIVATE/ssh/$machine" "${quiet[@]}" -- "$machine" "sudo --$words"
}

# prints <text> <command>...     run it, and fail when it prints something else
prints() {
  local said; said=$("${@:2}") || return
  [ "$said" = "$1" ] || { printf 'stop: it must print "%s", and it printed "%s"\n' "$1" "$said" >&2; return 1; }
}

# matches <pattern> <command>... run it, and fail when what it prints does not fit the pattern
matches() {
  local said; said=$("${@:2}") || return
  [[ $said =~ $1 ]] || { printf 'stop: what it printed does not fit "%s": "%s"\n' "$1" "$said" >&2; return 1; }
}

# answer <command>...            ANSWER is `yes` when it succeeds, else `no`. Fails when nobody can reach the machine.
answer() {
  local status=0
  "$@" > /dev/null 2> "$PRIVATE/error" || status=$?
  [ "$status" -ne 255 ] || { cat -- "$PRIVATE/error" >&2; return 1; }
  # shellcheck disable=SC2034  # the pages read it
  if [ "$status" -eq 0 ]; then ANSWER=yes; else ANSWER=no; fi
}

# again <pause> <limit> <command>...   repeat it until it succeeds; both in seconds
again() {
  local pause=$1 end=$((SECONDS + $2)); shift 2
  until "$@"; do
    [ "$SECONDS" -lt "$end" ] || { echo "gave up: $1" >&2; return 1; }
    sleep "$pause"
  done
}
