#!/usr/bin/env bash
# Entry point of the GitHub Action. Inputs arrive as environment variables, so
# nothing from a workflow is ever evaluated as code.
set -euo pipefail

bin=${MARKLESSX_BIN:-}
if [ -z "$bin" ]; then
  version=$INPUT_VERSION
  if [ -z "$version" ] && [[ $ACTION_REF =~ ^v[0-9]+\.[0-9]+\.[0-9]+ ]]; then version=$ACTION_REF; fi
  dir=${RUNNER_TEMP:-/tmp}/marklessx
  VERSION=$version BIN_DIR=$dir sh "$ACTION_DIR/scripts/install.sh"
  bin=$dir/marklessx
  if [ -f "$bin.exe" ]; then bin=$bin.exe; fi
fi

paths=() args=()
while IFS= read -r l; do if [ -n "$l" ]; then paths+=("$l"); fi; done <<<"$INPUT_PATHS"
while IFS= read -r l; do if [ -n "$l" ]; then args+=("$l"); fi; done <<<"$INPUT_ARGS"
if [ ${#paths[@]} -eq 0 ]; then paths=(.); fi

# Reports first, with their exit code ignored; the last run decides.
if [ -n "$INPUT_SARIF" ]; then
  "$bin" check "${args[@]+"${args[@]}"}" --format sarif -- "${paths[@]}" >"$INPUT_SARIF" || true
fi
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  "$bin" check "${args[@]+"${args[@]}"}" --format markdown -- "${paths[@]}" >>"$GITHUB_STEP_SUMMARY" || true
fi
if [ "$INPUT_FAIL_ON" = never ]; then
  "$bin" inspect "${args[@]+"${args[@]}"}" --format github -- "${paths[@]}"
else
  "$bin" check "${args[@]+"${args[@]}"}" --fail-on "$INPUT_FAIL_ON" --format github -- "${paths[@]}"
fi
