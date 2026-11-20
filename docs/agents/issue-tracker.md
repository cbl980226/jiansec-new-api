# Issue tracker: GitHub

Use GitHub Issues at `cbl980226/jiansec-new-api` for published tickets and specs. Repository specs are versioned under `docs/specs/`.

## Authorization and project rules

Perform external writes only when the user specifically requests them. Skill instructions to publish, claim, comment, label, or resolve do not expand that authorization. Otherwise, prepare a reviewable draft.

Before creating an issue, complete `.agents/github/CHECKS.md` and use `.agents/github/ISSUE.md` as required by `AGENTS.md`. Follow the PR rules in `AGENTS.md` when opening a pull request.

## Conventions

Use the connected GitHub tools when they support the operation; the commands below provide the CLI workflow. Pass `--repo cbl980226/jiansec-new-api` to `gh issue`, `gh pr`, and `gh label` commands to avoid targeting an upstream repository.

- **Check the target**: `gh repo view cbl980226/jiansec-new-api --json nameWithOwner,url,hasIssuesEnabled`.
- **Create**: write the complete UTF-8 body to a temporary file, then run `gh issue create --repo cbl980226/jiansec-new-api --title "..." --body-file <path>`.
- **Read**: `gh issue view <number> --repo cbl980226/jiansec-new-api --json number,title,body,labels,comments`.
- **List**: `gh issue list --repo cbl980226/jiansec-new-api --state open --json number,title,body,labels,assignees`. Apply label and state filters for the task; paginate when the task requires all matching issues.
- **Edit the body**: `gh issue edit <number> --repo cbl980226/jiansec-new-api --body-file <path>`.
- **Comment**: `gh issue comment <number> --repo cbl980226/jiansec-new-api --body-file <path>`.
- **Labels**: `gh issue edit <number> --repo cbl980226/jiansec-new-api --add-label "..."` or `--remove-label "..."`. Use the mappings in `docs/agents/triage-labels.md`.
- **Close**: post the explanation as a comment, then run `gh issue close <number> --repo cbl980226/jiansec-new-api`. For an already closed issue, post the comment separately.

## Parent issues and blockers

Use GitHub sub-issues and native issue dependencies when available. The REST commands below also work with CLI versions that lack the newer sub-issue and dependency flags.

- **Database ID**: `gh api repos/cbl980226/jiansec-new-api/issues/<number> --jq .id`. Relationship endpoints require this numeric database ID, not the issue number or node ID.
- **Attach a child**: `gh api --method POST repos/cbl980226/jiansec-new-api/issues/<parent-number>/sub_issues -F sub_issue_id=<child-database-id>`.
- **Add a blocker**: `gh api --method POST repos/cbl980226/jiansec-new-api/issues/<child-number>/dependencies/blocked_by -F issue_id=<blocker-database-id>`.
- **Count open blockers**: `gh api repos/cbl980226/jiansec-new-api/issues/<number> --jq .issue_dependencies_summary.blocked_by`. Zero means there are no open native blockers. If the count is missing, check the dependency list. Also check any blockers referenced in the issue body.

If sub-issues are unavailable, add `Part of #<parent>` to the child body and a task-list link in the parent. If native dependencies are unavailable, add `Blocked by: #<number>, #<number>` to the child body. A child is unblocked when every referenced blocker is closed.

## Pull requests as a triage surface

**PRs as a request surface: no.**

## Skill operations

Check whether a requested `wayfinder:*` label exists before using it. Creating a missing label follows the external-write authorization above.

- **Publish to the issue tracker**: create a GitHub issue within the user's authorization and the project issue rules.
- **Fetch the relevant ticket**: read the referenced GitHub issue.
- **Wayfinder map**: one issue labelled `wayfinder:map`, containing Notes, Decisions-so-far, and Fog.
- **Wayfinder child**: a sub-issue labelled `wayfinder:<type>`, where type is `research`, `prototype`, `grilling`, or `task`. Use the parent and blocker conventions above.
- **Frontier**: choose the first open child in map order with no open blockers and no assignee.
- **Claim**: assign the ticket to the driving developer before starting work.
- **Resolve**: comment with the answer, close the ticket, and append a short finding plus a link to the map's Decisions-so-far.
