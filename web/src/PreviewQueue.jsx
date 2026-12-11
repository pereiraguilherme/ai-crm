import React, { useEffect, useLayoutEffect, useRef, useState } from 'react'
import ReviewSharing from './ReviewSharing.jsx'
import { expiryDeadline } from './serverClock.js'
import { LoadState, Select, Timestamp, segment, useLoad } from './StaffUI.jsx'

const pollInterval = 2000
const statusLabels = {
  queued: 'Queued',
  pending: 'Pending',
  preparing: 'Preparing',
  ready: 'Ready',
  partial: 'Partially ready',
  failed: 'Failed',
  expired: 'Expired',
}
const errors = {
  shared_drive_unconfigured: 'Set up the agency’s Shared Drive before preparing previews.',
  drive_wrong_drive: 'Choose a file from this agency’s Shared Drive.',
  drive_access_denied: 'Check whether the worker can download this file.',
  drive_file_unavailable: 'Check whether the file is still available in the Shared Drive.',
  drive_auth: 'Check the agency’s Shared Drive credentials before retrying.',
  drive_source_changed: 'The Drive source changed. Submit a new version with the current Drive file version.',
  drive_checksum_mismatch: 'The Drive file could not be verified. Check the source file and submit it again.',
  unsupported_media: 'This file format is unsupported. Replace the file and submit a new version.',
  file_size_limit: 'A source file exceeds 500 MB. Replace the file or deselect this piece.',
  review_size_limit: 'This piece would exceed the 2,500 MB batch limit. Deselect pieces or submit smaller files.',
  submitted_version_unavailable: 'This submitted version is unavailable. Choose another submission.',
}

function isActive(status) {
  return status === 'queued' || status === 'preparing'
}

function PreparationResult({ result, titles, clientName, pollError }) {
  return <section aria-label="Latest preparation">
    <h4>Latest preparation · {clientName}</h4>
    <p role="status">{statusLabels[result.status] ?? result.status}</p>
    {result.expiresAt && <p>{result.status === 'expired' ? 'Expired at' : 'Expires at'} <Timestamp value={result.expiresAt} /></p>}
    {pollError && <p role="alert">{pollError.message}</p>}
    <ul className="entries">{result.pieces.map(piece => <li key={piece.contentId}>
      <strong>{titles.get(piece.versionId) ?? piece.contentId}</strong>
      {' · '}{statusLabels[piece.status] ?? piece.status}
      {piece.errorCode && <div>{piece.failedSourceIndex && <strong>File {piece.failedSourceIndex}
        {piece.failedSourceName && ' · ' + piece.failedSourceName}{': '}</strong>}{errors[piece.errorCode] ?? `Preview preparation failed (${piece.errorCode}).`}</div>}
    </li>)}</ul>
  </section>
}

export default function PreviewQueue({ api, clients, clientNames, refresh, onShared }) {
  const [clientId, setClientId] = useState('')
  const [selection, setSelection] = useState(new Map())
  const [job, setJob] = useState(null)
  const [submitting, setSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState(null)
  const [pollError, setPollError] = useState(null)
  const mounted = useRef(false)
  const writing = useRef(false)
  const catalog = useLoad(api, clientId ? '/content?' + new URLSearchParams({ clientId }) : null, true, refresh)
  const available = new Map(catalog.items
    .filter(piece => piece.clientId === clientId && piece.submittedVersionId)
    .map(piece => [piece.id, piece]))
  // Keep checked submissions visible across page loads and keep their version IDs fixed.
  const options = new Map([...available, ...selection])
  const result = job?.result
  const id = result?.id
  const active = isActive(result?.status)
  const locked = submitting || (active && !pollError?.stopped)
  const failedVersions = new Set(result?.pieces.filter(piece => piece.status === 'failed').map(piece => piece.versionId))
  const hasSelectedFailures = [...selection.values()].some(piece => failedVersions.has(piece.submittedVersionId))

  useLayoutEffect(() => {
    mounted.current = true
    return () => { mounted.current = false }
  }, [])

  useEffect(() => {
    if (!active) return
    const controller = new AbortController()
    let timer = setTimeout(poll, pollInterval)

    async function poll() {
      try {
        const { record: updated, clockOffset } = await api('/preparations/' + segment(id), {
          signal: controller.signal, withClock: true,
        })
        if (controller.signal.aborted) return
        setJob(current => current?.result.id === id ? { ...current, result: updated, clockOffset } : current)
        setPollError(null)
        if (!isActive(updated.status)) return
      } catch (error) {
        if (controller.signal.aborted) return
        const stopped = [401, 403, 404].includes(error.status)
        setPollError({ stopped, message: stopped ? 'This preparation is unavailable.' : 'Could not refresh this preparation. Retrying…' })
        if (stopped) return
      }
      timer = setTimeout(poll, pollInterval)
    }

    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [api, id, active])

  const deadline = expiryDeadline(result?.expiresAt, job?.clockOffset)
  const canExpire = ['ready', 'partial', 'failed'].includes(result?.status)
  useEffect(() => {
    if (!canExpire || !Number.isFinite(deadline)) return
    const timer = setTimeout(() => {
      setJob(current => current?.result.id === id
        ? { ...current, result: { ...current.result, status: 'expired' } } : current)
    }, Math.max(0, deadline - performance.now()))
    return () => clearTimeout(timer)
  }, [id, deadline, canExpire])

  async function prepare(event) {
    event.preventDefault()
    if (writing.current || locked || !selection.size) return
    writing.current = true
    setSubmitting(true)
    setSubmitError(null)
    const titles = new Map([...selection.values()].map(piece => [piece.submittedVersionId, piece.title]))
    // The staff client keys write retries by body, so preserve a stable order.
    const versionIds = [...titles.keys()].sort()
    try {
      const { record, clockOffset, acknowledge } = await api('/preparations', { method: 'POST', body: JSON.stringify({ versionIds }) })
      if (mounted.current) {
        setJob({ result: record, titles, clockOffset })
        setPollError(null)
        acknowledge()
      }
    } catch (error) {
      if (mounted.current) setSubmitError(errors[error.code] ?? error.message)
    } finally {
      writing.current = false
      if (mounted.current) setSubmitting(false)
    }
  }

  return <details className="preview-queue">
    <summary>Preview queue</summary>
    <form onSubmit={prepare}>
      <fieldset disabled={locked}>
        <Select label="Client" name="previewClient" value={clientId} onChange={event => {
          setClientId(event.target.value)
          setSelection(new Map())
          setSubmitError(null)
        }}>
          <option value="">Choose a client</option>
          {clients.items.map(client => <option key={client.id} value={client.id}>{client.name}</option>)}
        </Select>
        <LoadState query={clients} />
        {clientId && <fieldset className="content-picker">
          <legend>Submitted pieces</legend>
          {options.size > 0 && <div className="content-picker-options">
            {[...options.values()].map(piece => <label key={piece.id}>
              <input type="checkbox" checked={selection.has(piece.id)}
                onChange={event => {
                  const checked = event.target.checked
                  setSelection(current => {
                    const next = new Map(current)
                    if (checked) next.set(piece.id, piece)
                    else next.delete(piece.id)
                    return next
                  })
                }} />
              {piece.title}
              {available.has(piece.id) && available.get(piece.id).submittedVersionId !== piece.submittedVersionId
                && ' (earlier submission)'}
            </label>)}
          </div>}
          {catalog.data && !options.size && !catalog.cursor && <p>No submitted pieces found.</p>}
          <LoadState query={catalog} />
        </fieldset>}
        <div className="row">
          <button disabled={!selection.size}>{submitting ? 'Queueing…' : 'Prepare previews'}</button>
          {hasSelectedFailures && <button type="button" className="secondary" onClick={() => {
            setSelection(current => new Map([...current].filter(([, piece]) => !failedVersions.has(piece.submittedVersionId))))
          }}>Deselect failed pieces</button>}
        </div>
      </fieldset>
      {submitError && <p role="alert">{submitError}</p>}
    </form>
    {result && <PreparationResult result={result} titles={job.titles}
      clientName={clientNames.get(result.clientId) ?? result.clientId} pollError={pollError} />}
    {clientId && <ReviewSharing key={clientId} api={api} clientId={clientId}
      preparation={result?.clientId === clientId ? result : null} titles={job?.titles} onShared={onShared} />}
  </details>
}

export function StaffPreviewQueue({ api, visible, refresh, onShared }) {
  const clients = useLoad(api, visible ? '/clients' : null, true)
  const clientNames = new Map(clients.items.map(client => [client.id, client.name]))
  return <div hidden={!visible}>
    <PreviewQueue api={api} clients={clients} clientNames={clientNames} refresh={refresh} onShared={onShared} />
  </div>
}
