## What this proposes

The workspace gives agency staff one place to turn meeting transcripts into versioned briefs and assigned tasks, produce creative work, and track delivery. Staff can work through React or Codex over MCP, with the Go API enforcing permissions and auditing writes from both. Managers share exact submitted content versions through a replaceable 10-minute link, and customers decide separately on each piece. The dashboard uses recorded customer approvals and manually recorded publication times to evaluate separate deadlines.

## How the existing system works, per this document

The document describes today’s problem as a coordination gap. A meeting can change the brief, the assignment, and the draft, and separate updates can leave contributors with stale instructions or customers reviewing the wrong version. The document gives no baseline for the current repository, deployed services, or data model, so a new reader cannot tell which pieces of the implementation plan already exist.

## Findings

1. **Blocker — Replacement does not define what happens to pieces omitted from the new link.** The manager may choose a different set of pieces, and activation moves only the new selection to In Review. The plan leaves an omitted, undecided piece without a customer decision path while its card can still show In Review. Define the transition for omitted pieces and specify how it interacts with manual moves and any other active review. [Feature, lines 20–21](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:20) · [Detailed plan, line 135](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:135)

2. **Blocker — The dashboard has no rule for choosing which version’s approval satisfies the milestone.** Decisions identify a submitted version, while the deadline and dashboard status belong to the piece. If a manager submits a new version after an earlier approval, readers cannot tell whether the earlier timestamp still counts. Define which approval the dashboard uses after resubmission or replacement, and add a verification case covering an approved version followed by a newer submission. [Feature, lines 72–73](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:72) · [Detailed plan, line 137](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:137)

3. **Major — Preview retention has a gap between preparation and sharing.** The worker must store playable previews before sharing starts, but cleanup is described as deleting copies that no active review needs. A ready preview could be deleted before the manager shares it, or abandoned preparation could leave objects behind. Define what retains a preview between readiness and activation, when that retention expires, and how cleanup handles activation in progress. [Feature, lines 88–92](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:88) · [Detailed plan, lines 132–135](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:132)

4. **Major — The contributor access rule leaves several record checks open to interpretation.** “Relevant client visual identity” and “linked creative work” do not say whether access requires a current assignment, which relationship grants it, or when it ends. The staff app and MCP can share a Go API and still expose different capabilities if these rules remain implicit. Define the record relationship and allowed actions for each contributor operation, including what happens after reassignment or unlinking. [Feature, lines 69–77](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:69) · [Detailed plan, lines 124–129](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:124)

5. **Major — The local demo instructions put the sign-in prerequisite after the first authenticated step.** The quick start sends readers from `make up` and `make seed` straight to the staff dashboard, but seed identity mapping depends on prior provider configuration. A fresh-checkout reader cannot tell whether the dashboard should work at that point. Put the identity configuration and mapping steps before staff sign-in, or explicitly describe what the demo can show before they are complete. [Detailed plan, lines 154–174](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:154)

6. **Major — The implementation plan lacks a starting point.** The architecture and file table describe the target system, but the reader cannot tell whether this is a greenfield build or whether existing services, data, or entry points need to be preserved. State the baseline explicitly. If the repo already has relevant components, briefly identify what the plan reuses or migrates. [Feature, lines 43–62](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:43) · [Detailed plan, lines 113–120](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:113)

No false compromise detected.

Both required reads were available. No files were edited.
