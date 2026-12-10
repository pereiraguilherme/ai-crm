# Provider validation

Local verification uses signed token fixtures, test staff identities, Drive fixtures, and private SeaweedFS. These checks cover the local workflows and tenant permissions. Live provider validation remains open.

| Checkpoint | Status | Evidence required |
| --- | --- | --- |
| Auth0 web sign-in | Pending a development Auth0 tenant | Sign in as the demo manager and contributor and compare the agency and role returned by Go to their configured memberships. |
| Shared Drive | Pending access to a development Shared Drive | Use the worker account to prepare previews from actual versioned files and verify replacement, playback, and expiry cleanup. |
| Codex delegated token exchange | Deferred | Sign in through Codex, exchange its service token for the Go audience, and verify Go resolves the same membership as React. Confirm a delegated write attributes the staff actor and service and an MCP-only token fails the Go audience check. |

The first release follows the web path while the Codex checkpoint is pending. The Python MCP service depends on the live checkpoint described in the [approved design](../designs/marketing-agency-workspace.md).
