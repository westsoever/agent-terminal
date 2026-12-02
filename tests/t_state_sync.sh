#!/usr/bin/env bash
# state-sync.sh: two "machines" (two AGENT_HOMEs) share one bare remote; nothing here reaches the network.
# shellcheck source=lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
S="$BIN/state-sync.sh"
export STATE_SYNC_FG=1
export NOTIFY_QUIET_END=0 NOTIFY_QUIET_START=24 NOTIFY_BUDGET=99 NOTIFY_COOLDOWN_MINS=0   # every banner is delivered (dry run)
REMOTE="$WORK/state.git"; git init -q --bare -b main "$REMOTE"
A="$WORK/mac-a"; B="$WORK/mac-b"
on() { local h=$1; shift; AGENT_HOME="$h" STATE_SYNC_DIRS="$h" "$S" "$@"; }

# machine A: existing state, a secret and a log that must stay local
mkdir -p "$A/sessions/s-a" "$A/secret" "$A/tokens"
echo "status: done" >"$A/sessions/s-a/STATE.md"; : >"$A/sessions/s-a/.meta.flock"
echo "hunter2" >"$A/secret/key"; echo tok >"$A/tokens/t"; echo log >"$A/events.jsonl"
on "$A" init "$REMOTE" >/dev/null
files=$(git --git-dir="$REMOTE" ls-tree -r --name-only main)
assert_contains "init A: session state pushed" "$files" "sessions/s-a/STATE.md"
assert_not_contains "init A: secret/ stays local" "$files" "secret/"
assert_not_contains "init A: tokens/ stays local" "$files" "tokens/"
assert_not_contains "init A: events.jsonl stays local" "$files" "events.jsonl"
assert_not_contains "init A: lock files stay local" "$files" ".meta.flock"

# machine B: its own sessions, then init from the same remote
mkdir -p "$B/sessions/s-b"; echo "status: idle" >"$B/sessions/s-b/NEXT.md"
on "$B" init "$REMOTE" >/dev/null
assert_file "init B: gets A's session" "$B/sessions/s-a/STATE.md"
assert_contains "init B: pushes its own session" "$(git --git-dir="$REMOTE" ls-tree -r --name-only main)" "sessions/s-b/NEXT.md"

# a later change on B reaches A through the hooks' sync
echo "status: working" >"$B/sessions/s-b/STATE.md"
printf '{}' | on "$B" end
on "$A" sync
assert_file "sync: A gets B's new file" "$A/sessions/s-b/STATE.md"
assert_file "sync: A got B's init session" "$A/sessions/s-b/NEXT.md"

nlines() { grep -c $'\tdry-run\t.*State sync of' "$1/notify.log" 2>/dev/null || true; }

# the same file changed on both: merge aborted, nothing forced, A keeps its version, one banner
echo "from A" >"$A/sessions/s-a/STATE.md"; echo "from B" >"$B/sessions/s-a/STATE.md"; echo mine >"$A/sessions/s-a/a-only.md"
on "$B" sync
on "$A" sync; rc=$?
assert_eq "conflict: sync reports failure" "1" "$rc"
assert_eq "conflict: A's file untouched" "from A" "$(cat "$A/sessions/s-a/STATE.md")"
assert_contains "conflict: logged" "$(cat "$A/state-sync.log")" "conflicts"
assert_eq "conflict: remote keeps B's version" "from B" "$(git --git-dir="$REMOTE" show main:sessions/s-a/STATE.md)"
assert_no_file "conflict: no merge left open" "$A/.git/MERGE_HEAD"
assert_eq "conflict: A stays on its branch" "main" "$(git -C "$A" symbolic-ref --short HEAD)"
assert_eq "conflict: ignored local files survive" "hunter2" "$(cat "$A/secret/key")"
assert_file "conflict: A-only session file survives the abort" "$A/sessions/s-a/a-only.md"
assert_file "conflict: the meta lock file survives the abort" "$A/sessions/s-a/.meta.flock"
on "$A" sync
assert_eq "conflict: reported once, not on every sync" "1" "$(nlines "$A")"
git -C "$A" merge -q -X theirs --no-edit origin/main   # the human resolves it
on "$A" sync; assert_eq "resolved: sync succeeds" "0" "$?"
assert_no_file "resolved: the report stamp is cleared" "$A/.git/state-sync.alerted"

# diverged: both commit different files; A merges B's without leaving its branch
echo a >"$A/sessions/s-a/a.md"; echo b >"$B/sessions/s-b/b.md"
on "$B" sync; on "$A" sync
assert_file "diverged: A gets B's file" "$A/sessions/s-b/b.md"
assert_eq "diverged: A merged (two parents)" "2" "$(git -C "$A" log -1 --format=%p | wc -w | tr -d ' ')"
assert_eq "diverged: A on main" "main" "$(git -C "$A" symbolic-ref --short HEAD)"
on "$B" sync

# the same meta written on both Macs: merged key by key, the higher updated= wins shared keys
printf 'started=1\nstate=idle\nupdated=10\n' >"$A/sessions/s-a/meta"; on "$A" sync; on "$B" sync
printf 'started=1\nstate=done\nupdated=20\nspoken_for=20\n' >"$A/sessions/s-a/meta"
printf 'started=1\nstate=ended\nupdated=30\ntok_offset=7\n' >"$B/sessions/s-a/meta"
on "$B" sync; on "$A" sync; rc=$?
assert_eq "meta: sync succeeds" "0" "$rc"
m=$(cat "$A/sessions/s-a/meta")
assert_contains "meta: the merge rule reached the remote" "$(git --git-dir="$REMOTE" show main:.gitattributes)" "merge=agentmeta"
assert_contains "meta: newer side's state" "$m" "state=ended"
assert_contains "meta: newer side's updated" "$m" "updated=30"
assert_contains "meta: key only on A kept" "$m" "spoken_for=20"
assert_contains "meta: key only on B kept" "$m" "tok_offset=7"
assert_eq "meta: pushed" "$m" "$(git --git-dir="$REMOTE" show main:sessions/s-a/meta)"
on "$B" sync

# meta that is not key=value: no guess, the merge aborts and is reported once
printf 'state=done\nupdated=40\n' >"$A/sessions/s-a/meta"
printf '<<<<<<< broken\nupdated=50\n' >"$B/sessions/s-a/meta"
on "$B" sync; n0=$(nlines "$A")
on "$A" sync; rc=$?
assert_eq "bad meta: sync reports failure" "1" "$rc"
assert_eq "bad meta: A's meta untouched" "$(printf 'state=done\nupdated=40')" "$(cat "$A/sessions/s-a/meta")"
assert_no_file "bad meta: merge aborted" "$A/.git/MERGE_HEAD"
on "$A" sync
assert_eq "bad meta: one banner" "$((n0 + 1))" "$(nlines "$A")"
git -C "$A" merge -q -s ours --no-edit origin/main; on "$A" sync; on "$B" sync

# a rebase left open (the 2026-12-01 failure): found before the detached-HEAD check, reported once
mkdir "$A/.git/rebase-merge"; n0=$(nlines "$A")
on "$A" sync; rc=$?
assert_eq "stuck rebase: sync reports failure" "1" "$rc"
assert_contains "stuck rebase: logged as such" "$(tail -1 "$A/state-sync.log")" "rebase or merge is in progress"
on "$A" sync
assert_eq "stuck rebase: one banner" "$((n0 + 1))" "$(nlines "$A")"
rmdir "$A/.git/rebase-merge"; on "$A" sync; assert_eq "stuck rebase: clears" "0" "$?"

# stop is throttled; STATE_SYNC_OFF turns everything off
echo x >"$B/sessions/s-b/x"; printf '{}' | AGENT_HOME="$B" STATE_SYNC_DIRS="$B" STATE_SYNC_GAP=600 "$S" stop
echo y >"$B/sessions/s-b/y"; printf '{}' | AGENT_HOME="$B" STATE_SYNC_DIRS="$B" STATE_SYNC_GAP=600 "$S" stop
files=$(git --git-dir="$REMOTE" ls-tree -r --name-only main)
assert_contains "stop: first stop syncs" "$files" "sessions/s-b/x"
assert_not_contains "stop: second stop within the gap waits" "$files" "sessions/s-b/y"
echo z >"$B/sessions/s-b/z"; STATE_SYNC_OFF=1 on "$B" sync
assert_not_contains "off: nothing synced" "$(git --git-dir="$REMOTE" ls-tree -r --name-only main)" "sessions/s-b/z"

# a folder that is no git repo is left alone
mkdir -p "$WORK/plain"; on "$WORK/plain" sync; assert_eq "no repo: no-op" "0" "$?"
exit 0
