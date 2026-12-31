#!/usr/bin/env bash
set -euo pipefail
base=$(cat VERSION)
number='(0|[1-9][0-9]*)'
if [[ ! $base =~ ^$number\.$number\.$number$ ]]; then
  echo 'VERSION 必须为 主版本.次版本.补丁' >&2
  exit 1
fi
if [[ $GITHUB_EVENT_NAME == push && $GITHUB_REF_TYPE == tag ]]; then
  if [[ $GITHUB_REF_NAME != "v$base" ]]; then
    echo "发布标签必须为 v$base" >&2
    exit 1
  fi
  echo "tag=v$base"
  echo "value=v$base"
else
  echo "value=v$base-dev.${GITHUB_SHA::8}"
fi
