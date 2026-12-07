# Sourced by run.sh, prep-repo.sh and tx (after they set S = this harness dir).
# Each copied harness gets its own tmux socket and demo HOME, derived from its path, so takes recorded from two
# workspaces at once never kill each other's tmux server or wipe each other's HOME. One harness = one take at a time.
LV_ID="$(printf %s "$S" | shasum | cut -c1-8)"
export LV_SOCK="${LV_SOCK:-lv-$LV_ID}"
export DEMO_HOME="${DEMO_HOME:-/Users/Shared/lvdemo-$LV_ID}"
LV_MARK=".launch-video-demo-home"  # prep-repo.sh only ever deletes a HOME that carries this marker
