#!/usr/bin/env bash
set -euo pipefail
: "${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is required}"
: "${GITHUB_TOKEN:?GITHUB_TOKEN is required}"
[[ "$GITHUB_REPOSITORY" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || exit 1
# Git reads the workflow token through its credential helper, never from a URL.
export GIT_CONFIG_COUNT=1
export GIT_CONFIG_KEY_0=credential.helper
export GIT_CONFIG_VALUE_0='!f() { echo username=x-access-token; echo "password=$GITHUB_TOKEN"; }; f'
export GIT_TERMINAL_PROMPT=0
case "${1:-}" in
  restore)
    git init .sync-state
    git -C .sync-state remote add origin "https://github.com/$GITHUB_REPOSITORY.git"
    status=0
    git -C .sync-state ls-remote --exit-code origin refs/heads/predictor-state >state-ref.txt || status=$?
    if [ "$status" = 0 ]; then
      git -C .sync-state fetch --depth=1 origin predictor-state
      git -C .sync-state checkout -b predictor-state FETCH_HEAD
    elif [ "$status" = 2 ]; then
      git -C .sync-state checkout --orphan predictor-state
    else
      echo 'Could not read the state branch; refusing to initialize over a network error.' >&2
      exit "$status"
    fi
    rm -f state-ref.txt
    # A previous hosted runner cannot still own a lock in this new checkout.
    rm -f .sync-state/sync.lock
    ;;
  save)
    git -C .sync-state config user.name github-actions[bot]
    git -C .sync-state config user.email '41898282+github-actions[bot]@users.noreply.github.com'
    [ ! -f .sync-state/state.gob ] || git -C .sync-state add state.gob
    [ ! -d .sync-state/results ] || git -C .sync-state add -- results ':(exclude,glob)results/**/.partial-*'
    if [ -n "$(git -C .sync-state diff --cached --name-only)" ]; then
      git -C .sync-state commit -m 'Update public contest sync state'
      git -C .sync-state push origin HEAD:refs/heads/predictor-state
    fi
    ;;
  *) echo 'Usage: state-store.sh restore|save' >&2; exit 2 ;;
esac
