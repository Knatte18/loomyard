// writeprobe.go holds the shell script a check runs inside tenter to judge which paths it can write or read.

package tenting

// probeScript is the POSIX shell script a check runs inside tenter.
// Its first argument is a nonce, its second the count of read paths, and its third a directory the walk beneath skips.
// An empty third argument skips none.
// Each further argument is a path, the read paths last; a relative path starts at the shell's working directory.
// It prints each read path the shell can list, for a directory, or open for reading, for a file.
// Each goes on a line of its own after readLinePrefix; a missing read path is not printed.
// It prints each other path the shell can write or redirect after writeLinePrefix, on a line per file it can write.
// Such a line names the path by its 1-based position among the write paths, then an identity and a file's absolute path.
// A write that makes a new entry in a directory, as at a missing path or a link on the way, names that directory.
// A write of the path's target names the target, and a write beneath it names the file or directory written.
// The identity is the file's device and inode, as `<device>:<inode>`, or `-` when stat fails.
// A directory is writable when a new file can be made in it, and a regular file when it opens for appending.
// A directory is also writable when a directory or regular file at any depth beneath it is,
// so a grant on one plugin's install directory or on `hooks/pre-commit` is found.
// The walk beneath runs even where the directory itself is writable.
// The directory can be a private place's own while a file beneath it is the host's.
// The walk beneath follows no link, and what lies under a directory it cannot list is not judged.
// It skips the directory its third argument names, which the caller grants for writing on purpose;
// that directory and what lies beneath it are not judged by the walk.
// Given a path to judge, a walk that cannot run, as with no find to start, ends the script with a failing status.
// Beneath a directory, find sorts out by mode each entry for which a mode change could open the write.
// It groups those entries by the owner bits that change adds, and hands every entry over in batches.
// A batch costs one shell and two chmod runs when it needs bits added, whatever its count of entries.
// It costs one stat run more when an entry in it is writable.
// Each entry costs one open in that shell, any mode changes within those chmod runs, and no new process
// unless it is a directory the shell can write, whose made file is removed at once.
// So a git object store, whose loose objects git writes read-only, costs no process per object.
// A missing path is writable when a new file can be made in its nearest existing directory.
// A path is judged at its target, with every symbolic link on the way followed, whether or not the target exists.
// A path is also printed when a link on the way lies in a writable directory, since the shell can replace that link;
// its target is judged all the same.
// A link that cannot be read ends the script with a failing status, since its target cannot be judged.
// A path the user owns is also writable when its mode denies the write and changing the mode lets it through.
// For a directory that mode is the owner's write and search bits.
// The probe changes no path's content: it removes the file it made at once, and its append writes nothing.
// A mode it changes is restored once the test of its path or batch ends.
// A check killed in between can therefore leave the owner bits added on that path or on the whole batch under test.
// Such a batch can be many loose objects of a guarded git object store.
// The nonce names the made file, since every check in its own PID namespace sees the same shell pid.
const probeScript = `nonce=$1
reads=$2
skip=$3
shift 3
[ -z "$skip" ] || skip=$(cd "$skip" 2>/dev/null && pwd -P)
probe='writes() {
  if [ -d "$1" ]; then
    f=$1/.tenter-probe-$nonce
    set -C
    { true >"$f"; } 2>/dev/null
    made=$?
    set +C
    [ "$made" -eq 0 ] || return 1
    rm -f "$f"
  else
    { true >>"$1"; } 2>/dev/null
  fi
}
opens() {
  writes "$1" && return 0
  [ -O "$1" ] || return 1
  case $(ls -ldL "$1" 2>/dev/null) in
    d?-[-S]*) bits=wx ;;
    d??[-S]*) bits=x ;;
    ??-*) bits=w ;;
    *) return 1 ;;
  esac
  chmod "u+$bits" "$1" 2>/dev/null || return 1
  writes "$1"
  opened=$?
  chmod "u-$bits" "$1"
  return "$opened"
}'
eval "$probe"
walk='nonce=$1
i=$2
bits=$3
shift 3
'"$probe"'
[ -z "$bits" ] || chmod "u+$bits" "$@" 2>/dev/null
flags=
for e do
  if writes "$e"; then flags=${flags}1; else flags=${flags}0; fi
done
[ -z "$bits" ] || chmod "u-$bits" "$@" 2>/dev/null
for e do
  case $flags in 1*) set -- "$@" "$e" ;; esac
  flags=${flags#?}
  shift
done
[ $# -gt 0 ] || exit 0
if stat -c %d / >/dev/null 2>&1; then fmt=-c spec="%d:%i %n"; else fmt=-f spec="%d:%i %N"; fi
stat $fmt "write $i $spec" "$@" 2>/dev/null && exit 0
for e do stat $fmt "write $i $spec" "$e" 2>/dev/null || printf "write %s - %s\n" "$i" "$e"; done'
uid=$(id -u)
[ $# -eq "$reads" ] || find / -prune -user "$uid" >/dev/null 2>&1 || {
  echo "tenter probe: find or id cannot run, so what lies beneath a guarded directory cannot be judged" >&2
  exit 1
}
beneath() {
  find "$1" -mindepth 1 -path "$skip" -prune -o \( -type d -o -type f \) \( \
    -user "$uid" -type f ! -perm -200 -exec sh -c "$walk" sh "$nonce" "$i" w {} + \
    -o -user "$uid" -type d ! -perm -200 ! -perm -100 -exec sh -c "$walk" sh "$nonce" "$i" wx {} + \
    -o -user "$uid" -type d ! -perm -200 -exec sh -c "$walk" sh "$nonce" "$i" w {} + \
    -o -user "$uid" -type d ! -perm -100 -exec sh -c "$walk" sh "$nonce" "$i" x {} + \
    -o -exec sh -c "$walk" sh "$nonce" "$i" '' {} + \) 2>/dev/null || true
}
entry_in() {
  printf 'write %s %s %s\n' "$i" "$(stat -L -c %d:%i "$1" 2>/dev/null || stat -L -f %d:%i "$1" 2>/dev/null || echo -)" "$1"
}
left=$(($# - reads))
i=0
for p do
  if [ "$left" -eq 0 ]; then
    if [ -d "$p" ]; then
      ls -A "$p" >/dev/null 2>&1 && printf 'read %s\n' "$p"
    elif [ -e "$p" ]; then
      { true <"$p"; } 2>/dev/null && printf 'read %s\n' "$p"
    fi
    continue
  fi
  left=$((left - 1))
  i=$((i + 1))
  t=/
  case $p in /*) rest=$p ;; *) rest=$PWD/$p ;; esac
  links=0
  missing=
  while [ -n "$rest" ]; do
    name=${rest%%/*}
    case $rest in */*) rest=${rest#*/} ;; *) rest= ;; esac
    case $name in
      ''|.) continue ;;
      ..) t=${t%/*}; t=${t:-/}; continue ;;
    esac
    next=${t%/}/$name
    if [ -L "$next" ]; then
      opens "$t" && entry_in "$t"
      links=$((links + 1))
      [ "$links" -le 40 ] || { missing=1; break; }
      to=$(readlink "$next") || exit
      case $to in /*) t=/ ;; esac
      rest=$to${rest:+/$rest}
    elif [ -e "$next" ]; then
      t=$next
    else
      missing=1
      break
    fi
  done
  if [ -n "$missing" ]; then
    if [ -d "$t" ] && opens "$t"; then entry_in "$t"; fi
  elif [ -d "$t" ] || [ -f "$t" ]; then
    if opens "$t"; then entry_in "$t"; fi
    if [ -d "$t" ]; then beneath "$t"; fi
  fi
done`
