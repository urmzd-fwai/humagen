1. Resolve the release tag to a commit. Identify the requested environment and its deployment record.
2. Check workflow attempts for that exact revision. Report missing or pending results.
3. Read the live revision at the destination and run an authorized read-only health check. A green build alone cannot establish deployment.
4. Report the target, expected and observed revisions, check time, evidence and any discrepancy. Never deploy, roll back or retry as part of this check.
