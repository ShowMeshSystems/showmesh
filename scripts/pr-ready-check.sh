#!/usr/bin/env bash
# Verify the repository and GitHub state that can be checked mechanically
# before a ShowMesh pull request is called ready to merge. This does not run
# tests or perform a review; those results are reported separately in the PR.
set -euo pipefail

usage() {
  cat <<'USAGE'
Usage: scripts/pr-ready-check.sh  (or: make pr-ready-check)

PASS means the branch is clean and pushed, its open pull request is not a
draft, the CI run for the commit is finished with every job reported on the
pull request, every check passed, and the merge state is CLEAN.

The vuln job is not required. It must finish and be reported, but its failure
is printed and does not refuse the pull request, including when that failure
alone makes the merge state UNSTABLE.

SHOWMESH_PR_READY_EXPECTED_HEAD=<commit> also refuses if HEAD is not <commit>.
USAGE
}

case "${1:-}" in
  -h | --help)
    usage
    exit 0
    ;;
esac

fail() {
  echo "pr-ready-check: $*" >&2
  exit 1
}

command -v git >/dev/null 2>&1 || fail "git is not installed"
command -v gh >/dev/null 2>&1 || fail "gh is not installed"
command -v jq >/dev/null 2>&1 || fail "jq is not installed"

root="$(git rev-parse --show-toplevel 2>/dev/null)" || fail "not inside a Git repository"
cd "$root"

branch="$(git branch --show-current)"
[ -n "$branch" ] || fail "HEAD is detached"
[ "$branch" != "main" ] || fail "refusing to check main; use a task branch"

dirty="$(git status --porcelain --untracked-files=normal)"
[ -z "$dirty" ] || fail "working tree is not clean"

upstream="$(git rev-parse --abbrev-ref '@{upstream}' 2>/dev/null)" || \
  fail "branch has no upstream; push it before checking PR readiness"
head_oid="$(git rev-parse HEAD)"
expected_head="${SHOWMESH_PR_READY_EXPECTED_HEAD:-}"
if [ -n "$expected_head" ] && [ "$head_oid" != "$expected_head" ]; then
  fail "local HEAD $head_oid changed from the gated commit $expected_head"
fi
upstream_oid="$(git rev-parse '@{upstream}')"
[ "$head_oid" = "$upstream_oid" ] || \
  fail "local HEAD does not match $upstream; push the final commit first"

pr_json="$(gh pr view --json number,url,state,headRefOid,isDraft,mergeStateStatus,statusCheckRollup)" || \
  fail "could not read a pull request for branch $branch"

# A commit can carry several runs of one job. Keep the newest per workflow and
# job; run and job ids are used because a queued check has no start time.
pr_json="$(jq -c '
  .statusCheckRollup |= (
    group_by([.workflowName, .name // .context])
    | map(max_by([
        ((.detailsUrl // "") | capture("/runs/(?<run>[0-9]+)/job/(?<job>[0-9]+)") | [(.run | tonumber), (.job | tonumber)]) // [0, 0],
        .startedAt
      ]))
  )
' <<<"$pr_json")"

pr_number="$(jq -r '.number' <<<"$pr_json")"
pr_url="$(jq -r '.url' <<<"$pr_json")"
pr_state="$(jq -r '.state' <<<"$pr_json")"
pr_head="$(jq -r '.headRefOid' <<<"$pr_json")"
is_draft="$(jq -r '.isDraft' <<<"$pr_json")"
merge_state="$(jq -r '.mergeStateStatus' <<<"$pr_json")"

[ "$pr_state" = "OPEN" ] || \
  fail "no open pull request found for branch $branch (PR #$pr_number is $pr_state)"
[ "$pr_head" = "$head_oid" ] || \
  fail "PR #$pr_number head $pr_head does not match local HEAD $head_oid"
[ "$is_draft" = "false" ] || fail "PR #$pr_number is still a draft"
vuln_failed="$(jq '
  any(.statusCheckRollup[]; .workflowName == "CI" and .name == "vuln" and .conclusion == "FAILURE")
' <<<"$pr_json")"
check_count="$(jq '.statusCheckRollup | length' <<<"$pr_json")"
[ "$check_count" -gt 0 ] || fail "PR #$pr_number has no reported GitHub checks"

bad_checks="$(jq -r '
  [.statusCheckRollup[]
   | select((.workflowName == "CI" and .name == "vuln" and .conclusion == "FAILURE") | not)
   | {name: (.name // .context // "unnamed check"), result: (.conclusion // .state // "PENDING")}
   # gh reports an unfinished check run with an empty conclusion, not null.
   | if .result == "" then .result = "PENDING" else . end
   | select(.result != "SUCCESS")
   | "\(.name)=\(.result)"]
  | join(", ")
' <<<"$pr_json")"
[ -z "$bad_checks" ] || fail "PR #$pr_number has checks that have not passed: $bad_checks"

[ "$merge_state" != "UNKNOWN" ] || \
  fail "PR #$pr_number merge state is UNKNOWN: GitHub is still computing it; run the command again"
[ "$merge_state" = "CLEAN" ] || { [ "$merge_state" = "UNSTABLE" ] && [ "$vuln_failed" = "true" ]; } || \
  fail "PR #$pr_number merge state is $merge_state, not CLEAN"

# The rollup lists only what has been reported, so the full set of jobs comes
# from the CI run for this commit. A job added to ci.yml needs no change here.
runs_json="$(gh api "repos/{owner}/{repo}/actions/workflows/ci.yml/runs?head_sha=$head_oid&event=pull_request&per_page=100")" || \
  fail "could not read the CI runs for commit $head_oid"
run_json="$(jq -c '.workflow_runs | max_by(.run_number) // empty' <<<"$runs_json")"
[ -n "$run_json" ] || fail "PR #$pr_number has no CI run for commit $head_oid yet"

run_id="$(jq -r '.id' <<<"$run_json")"
run_result="$(jq -r 'if .status == "completed" then .conclusion else .status end' <<<"$run_json")"
[ "$run_result" = "success" ] || [ "$run_result" = "failure" ] || \
  fail "PR #$pr_number CI run $run_id is $run_result, not success"

jobs_json="$(gh api "repos/{owner}/{repo}/actions/runs/$run_id/jobs?per_page=100")" || \
  fail "could not read the jobs of CI run $run_id"
job_total="$(jq '.total_count' <<<"$jobs_json")"
job_listed="$(jq '.jobs | length' <<<"$jobs_json")"
[ "$job_listed" -gt 0 ] && [ "$job_listed" -eq "$job_total" ] || \
  fail "CI run $run_id lists $job_listed of $job_total jobs; cannot confirm the full set"

# A failed run is accepted only when vuln is the one job that did not succeed.
if [ "$run_result" = "failure" ]; then
  only_vuln="$(jq '
    [.jobs[] | select(.conclusion != "success") | [.name, .conclusion]] == [["vuln", "failure"]]
  ' <<<"$jobs_json")"
  [ "$only_vuln" = "true" ] || \
    fail "PR #$pr_number CI run $run_id is $run_result, not success"
fi

missing="$(jq -r --argjson pr "$pr_json" '
  ([.jobs[].name] - [$pr.statusCheckRollup[] | select(.workflowName == "CI") | .name]) | join(", ")
' <<<"$jobs_json")"
[ -z "$missing" ] || fail "PR #$pr_number has not reported these CI jobs: $missing"

echo "pr-ready-check: PASS"
echo "pull-request: #$pr_number $pr_url"
echo "commit: $head_oid"
if [ "$vuln_failed" = "true" ]; then
  echo "github-checks: $((check_count - 1)) passed"
  echo "vuln: failed (not required)"
else
  echo "github-checks: $check_count passed"
fi
echo "merge-state: $merge_state"
