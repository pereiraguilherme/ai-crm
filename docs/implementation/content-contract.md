# Content drafts and boards

The Task board uses task status. The Content board uses content stage. A task may link to several content pieces for the same agency and client. Managers set these links. Contributors can read and edit linked creative work only through a current assignment. Ordinary task URLs grant no access.

Staff routes use the authentication, version, and retry semantics in the [client and task contract](./client-task-contract.md). Paths are relative to `/api/staff`.

| Method and path | Contract |
| --- | --- |
| `GET /content`, `GET /content/{id}` | Managers see their agency's pieces. Contributors see pieces linked through a current assignment. The list supports client and cursor filters. |
| `POST /content` | A manager creates a card in Draft with a client, title, approval deadline, and publishing deadline. |
| `PATCH /content/{id}` | Eligible staff can change title, caption, layout, aspect ratio, and ordered media references. Managers can also change deadlines. |
| `PATCH /content/{id}/stage` | Eligible staff can move a card to any of Draft, In Review, Changes Requested, Approved, Scheduled, or Published. |
| `GET /content/{id}/versions`, `POST /content/{id}/versions` | Eligible staff can view versions or submit the current draft. Submission preserves the creative fields and ordered media references and returns the updated card and submitted version. |
| `PATCH /content/{id}/publication` | A manager records the actual publication time. The card keeps its current column. |

Both content deadlines are required and stored as UTC instants. The publishing deadline must be at or after the approval deadline. Managers enter date and time in their local time zone. Review decisions and publication timestamps supply dashboard evidence independently of manual board moves.

An asset reference contains the Drive file ID, the source version, and an optional display name. A submitted version freezes the values captured on the draft. The preview worker will separately verify the source version and Shared drive before fetching it. Preview preparation and customer decisions are subsequent stages.

[Approved design](../designs/marketing-agency-workspace.md)
