# Drive preview preparation

Managers queue a preparation with `POST /api/staff/preparations` and a `versionIds` array. Select one version per piece and keep each preparation within one client. The response contains the preparation ID and per-piece status. Poll `GET /api/staff/preparations/{id}` until the preparation is ready, partially ready, or failed.

The worker checks the current Drive version against the submitted version before and after download. It verifies the checksum supplied by Drive and rejects files outside the agency’s configured Shared drive. Source files have a 500 MB limit each. Successful pieces in a preparation have a combined 2,500 MB source limit. Failed pieces can be removed from the next selection. Conversion preserves source display geometry and produces browser-playable video.

Private previews expire 15 minutes after preparation finishes. The worker deletes expired copies through retryable cleanup jobs. Object names stay internal. Customer link activation, retention during review, and customer media access are covered by the next implementation phase.

## Local setup

Compose starts MongoDB, Go, React, the preview worker, and private SeaweedFS. `make up` can start without a Google credential or agency mapping. Set `MEDIA_DRIVE_BINDINGS` to a JSON object mapping agency IDs to distinct Shared drive IDs to enable preparation for those agencies. Set `GOOGLE_DRIVE_CREDENTIALS_FILE` to an absolute path to the worker’s credential file. Grant that Google identity read access to the configured Shared drives. Set the worker UID and GID so it can read the mounted credential. Use dedicated preview storage credentials for shared deployments.

Run `make test` for build and unit checks and `make integration-test` for the MongoDB preparation lifecycle with fixtures.

[Content contract](./content-contract.md) · [Google Drive file metadata](https://developers.google.com/workspace/drive/api/reference/rest/v3/files)
