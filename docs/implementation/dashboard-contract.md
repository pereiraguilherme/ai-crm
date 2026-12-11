# Manager dashboard

The dashboard gives managers task counts by board status and delivery counts for approval and publication. Each count opens matching records. Contributors continue to open their assigned tasks and content through the workspace boards.

| Method and path | Response |
| --- | --- |
| `GET /api/staff/dashboard` | The evaluation time in `asOf` and counts in `tasks`, `approval`, and `publication`. |
| `GET /api/staff/dashboard/records` | `items` with `id`, `title`, `clientId`, `status`, `dueAt`, and `completedAt`, plus `nextCursor` while more records are available. |

Both routes require a current manager membership. Both accept `clientId`, `mode` (`due` or `completed`), `start`, `end`, and `timeZone`. The default mode is `due`. Dates are local calendar dates in `YYYY-MM-DD` format. The query includes all instants that fall on the start date through the end date, including any repeated part of a date when the local clock moves back across midnight. Records without a timestamp for the chosen mode are excluded when a date filter is present.

The drill-down requires `metric` (`tasks`, `approval`, or `publication`), `status`, and `asOf` from the summary. It accepts `cursor` for subsequent pages. Reusing the summary's evaluation time keeps overdue classification consistent while paging. Task status keys are `backlog`, `todo`, `in_progress`, and `done`. Approval and publication keys are `pending`, `overdue`, `on_time`, and `late`.

Approval completion comes from a customer's approval of the most recently shared version. Publication completion uses the actual time a manager recorded. A completion at the deadline counts as on time. The dashboard displays instants in the viewer's browser time zone.

## Local demo

Configure Auth0 and demo subjects using the [web identity contract](./web-identity-contract.md), then run `make up` and `make seed`. The seed adds two clients, an example brief, assigned tasks, content cards, and historical milestone data. Repeat runs preserve workspace edits. Sign in as the configured demo manager to see the dashboard or as the contributor to see the assigned work.

`make integration-test` runs the review-to-dashboard journey against MongoDB. It uses test staff identities and fixture media to exercise draft submission, preview preparation, the customer session, private preview retrieval, customer approval, and the dashboard count and drill-down. Use the [Drive preview configuration](./preview-contract.md) to run that workflow with a real Shared Drive.

[Approved design](../designs/marketing-agency-workspace.md)
