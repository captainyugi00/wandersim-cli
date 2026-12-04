#!/usr/bin/env bash
# Validates PR title (Conventional Commits), branch name
# (<type>/<issue-no>-<slug>) and that the body closes an issue.
# Inputs come from the environment: TITLE, BRANCH, BODY.
set -euo pipefail

TYPES='feat|fix|chore|docs|test|ci|perf|refactor|build|style|revert'
fail=0

# The release PR comes from release-please (see CONTRIBUTING.md,
# "Releases"): its branch and body are generated and close no issue.
if [[ "${BRANCH}" == release-please--* ]]; then
  echo "release PR from release-please: flow check skipped"
  exit 0
fi

# Dependabot names its own branches and links no issue; its titles still
# have to be Conventional Commits (see .github/dependabot.yml).
dependabot=0
if [[ "${BRANCH}" == dependabot/* ]]; then
  dependabot=1
fi

# Dependabot capitalises its subjects ("Bump ..."); everyone else writes
# them in lowercase.
subject='[a-z]'
if [[ "${dependabot}" == 1 ]]; then
  subject='[A-Za-z]'
fi

if [[ ! "${TITLE}" =~ ^(${TYPES})(\([a-z0-9/-]+\))?!?:\ ${subject}.+ ]]; then
  echo "::error::PR title must follow Conventional Commits: '<type>(<scope>): <lowercase subject>' (got: ${TITLE})"
  fail=1
fi

if [[ "${dependabot}" == 1 ]]; then
  echo "dependabot PR: branch and issue checks skipped"
elif [[ ! "${BRANCH}" =~ ^(${TYPES})/([0-9]+)-[a-z0-9-]+$ ]]; then
  echo "::error::Branch must be '<type>/<issue-no>-<slug>' (got: ${BRANCH})"
  fail=1
else
  issue="${BASH_REMATCH[2]}"
  if ! grep -Eiq "(close[sd]?|fix(e[sd])?|resolve[sd]?) #${issue}\b" <<<"${BODY}"; then
    echo "::error::PR body must close the branch's issue: 'Closes #${issue}'"
    fail=1
  fi
fi

exit "${fail}"
