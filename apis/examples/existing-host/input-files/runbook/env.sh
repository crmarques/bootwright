# The shell functions of the pages. Written by Bootwright, for `bash`.
# Go to the folder of this file and load it: . ./env.sh
: "${RUN:?first set RUN to your private work folder, as README.md says}"
PAGES=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
export RUN PAGES
umask 077

# have <path>...            each value is in the work folder
have() {
  local path
  for path; do
    [ -s "$RUN/$path" ] || { echo "missing: $RUN/$path" >&2; return 1; }
  done
}

# value <path>              what the value holds
value() { cat -- "$RUN/$1"; }

# keep <path> <command>...  keep what the command prints, if it succeeds
keep() {
  local path=$RUN/$1; shift
  mkdir -p -- "${path%/*}" && "$@" > "$path.new" && [ -s "$path.new" ] && mv -- "$path.new" "$path"
}

encode() {
  local text; text=$(value "$2") || return
  case $1 in
    base64) printf %s "$text" | base64 --wrap=0 ;;
    json) printf %s "$text" | jq --raw-input --slurp . ;;
    *) printf %s "$text" ;;
  esac
}

# fill <file> <path>...     the file, with each @@path@@ replaced by its value. @@json:path@@ and
#                           @@base64:path@@ encode it.
fill() {
  local rest text='' mark how path; rest=$(cat -- "$1" && echo x) || return; rest=${rest%x}; rest=${rest%$'\n'}; shift
  while [[ $rest =~ @@((base64|json):)?([a-zA-Z0-9/._-]+)@@ ]]; do
    mark=${BASH_REMATCH[0]} how=${BASH_REMATCH[2]} path=${BASH_REMATCH[3]}
    text+=${rest%%"$mark"*}; rest=${rest#*"$mark"}
    case " $* " in *" $path "*) mark=$(encode "$how" "$path") || return ;; esac
    text+=$mark
  done
  printf '%s\n' "$text$rest"
}

# on <machine> <command>... run the command as root on that machine
on() {
  local machine=$1 words='' word; shift
  for word; do words+=" '${word//\'/\'\\\'\'}'"; done
  ssh -F "$RUN/ssh/$machine" -- "$machine" "sudo --$words"
}

# again <pause> <limit> <command>...   repeat it until it succeeds; both in seconds
again() {
  local pause=$1 end=$((SECONDS + $2)); shift 2
  until "$@"; do
    [ "$SECONDS" -lt "$end" ] || { echo "gave up: $1" >&2; return 1; }
    sleep "$pause"
  done
}

# files <Kind>/<name>       go to the folder for the files of this object
files() { mkdir -p -- "$RUN/files/$1" && cd -- "$RUN/files/$1" || return; }
