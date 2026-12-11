import React, { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { serverClockOffset } from './serverClock.js'

export const segment = encodeURIComponent

async function requestStaff(getToken, path, method, body, signal, key) {
  const token = await getToken()
  const response = await fetch('/api/staff' + path, {
    method, signal, cache: 'no-store',
    headers: {
      Authorization: 'Bearer ' + token,
      ...(key && { 'Content-Type': 'application/json', 'Idempotency-Key': key }),
    },
    body,
  })
  const receivedAt = performance.now()
  const data = await response.json().catch(error => {
    if (response.ok) throw error
    return {}
  })
  if (response.ok) {
    const clockOffset = serverClockOffset(data?.serverTime, response.headers.get('Date'), receivedAt)
    return { record: data, clockOffset }
  }
  const code = data?.error?.code ?? data?.code ?? data?.error
  const failure = new Error(
    response.status === 404 || response.status === 403 ? 'This record or action is unavailable to your account.' :
    code === 'version_conflict' ? 'This record changed. Load the saved values to review them alongside your draft.' :
    code === 'idempotency_conflict' ? 'This save key belongs to a different request. Check the saved record before submitting a changed draft.' :
    typeof code === 'string' ? code : 'Request failed (' + response.status + ').'
  )
  failure.code = code
  failure.status = response.status
  throw failure
}

async function writeStorageKey(agencyId, userId, method, path, body) {
  const input = new TextEncoder().encode(JSON.stringify([agencyId, userId, method, path, body]))
  const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', input))
  return 'staff-write:' + Array.from(digest, byte => byte.toString(16).padStart(2, '0')).join('')
}

export function useApi(getToken, agencyId, userId, changed) {
  const writes = useRef(new Map())
  return useCallback(async (path, { method = 'GET', body, signal, withClock = false } = {}) => {
    if (method === 'GET') {
      const result = await requestStaff(getToken, path, method, body, signal)
      return withClock ? result : result.record
    }

    const storageKey = await writeStorageKey(agencyId, userId, method, path, body)
    let pending = writes.current.get(storageKey)
    if (!pending) {
      let key = crypto.randomUUID()
      try {
        key = sessionStorage.getItem(storageKey) || key
        sessionStorage.setItem(storageKey, key)
      } catch {
        // Keep the key in memory when browser storage is unavailable.
      }
      pending = { key }
      writes.current.set(storageKey, pending)
    }
    pending.request ??= requestStaff(getToken, path, method, body, signal, pending.key).finally(() => {
      pending.request = null
      changed?.(path)
    })
    const result = await pending.request
    // A form that was closed during the write can retry with the same key.
    return { ...result, acknowledge: () => {
      if (writes.current.get(storageKey) !== pending) return
      writes.current.delete(storageKey)
      try {
        sessionStorage.removeItem(storageKey)
      } catch {
        // The in-memory key has already been cleared.
      }
    } }
  }, [getToken, agencyId, userId, changed])
}

export function useLoad(api, path, paginate = false, refresh = 0) {
  const [attempt, setAttempt] = useState(0)
  const [result, setResult] = useState({})
  const request = useRef(null)

  const load = useCallback(async (cursor, previous = [], previousClock) => {
    request.current?.abort()
    const controller = new AbortController()
    request.current = controller
    setResult({ path, attempt, refresh, loading: true, items: previous, cursor, clockOffset: previousClock })
    try {
      const url = cursor ? path + (path.includes('?') ? '&' : '?') + new URLSearchParams({ cursor }) : path
      const { record: data, clockOffset } = await api(url, { signal: controller.signal, withClock: true })
      if (!controller.signal.aborted) {
        setResult({ path, attempt, refresh, data, clockOffset: clockOffset ?? previousClock, items: paginate ? [...previous, ...data.items] : [], cursor: data.nextCursor })
      }
    } catch (error) {
      if (!controller.signal.aborted) setResult({ path, attempt, refresh, error, items: previous, cursor, clockOffset: previousClock })
    }
  }, [api, path, paginate, attempt, refresh])

  useEffect(() => {
    if (path) load()
    return () => request.current?.abort()
  }, [path, load])

  const current = result.path === path && result.attempt === attempt && result.refresh === refresh
    ? result : { loading: Boolean(path), items: [] }
  return {
    ...current,
    reload: () => setAttempt(value => value + 1),
    more: () => load(current.cursor, current.items, current.clockOffset),
  }
}

export function LoadState({ query }) {
  return <>
    {query.loading && <p role="status">Loading…</p>}
    {query.error && <p role="alert">{query.error.message}</p>}
    {query.error && !query.cursor && <button type="button" onClick={query.reload}>Retry</button>}
    {query.cursor && !query.loading && <button type="button" onClick={query.more}>
      {query.error ? 'Retry next page' : 'Load more'}
    </button>}
  </>
}

export function SaveForm({
  api, path, method, payload, saved, conflictPath = path, reloadDraft, label = 'Save', onBusyChange, onFailure, children,
}) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const [conflict, setConflict] = useState(null)
  const [latest, setLatest] = useState(null)
  const [loadError, setLoadError] = useState(null)
  const request = useRef(false)
  const mounted = useRef(false)
  useLayoutEffect(() => {
    mounted.current = true
    return () => { mounted.current = false }
  }, [])

  async function submit(event) {
    event.preventDefault()
    if (request.current || (conflict && !latest)) return
    let draft
    try {
      draft = payload(new FormData(event.currentTarget), latest)
      if (latest) draft.version = latest.version
      request.current = true
      setBusy(true)
      onBusyChange?.(true)
      setError(null)
      const { record, acknowledge } = await api(path, { method, body: JSON.stringify(draft) })
      if (mounted.current) {
        saved(record)
        acknowledge()
      }
    } catch (failure) {
      if (mounted.current) onFailure?.(failure)
      setError(failure)
      if (failure.code === 'version_conflict') {
        setConflict(draft)
        setLatest(null)
        setLoadError(null)
      }
    } finally {
      request.current = false
      setBusy(false)
      if (mounted.current) onBusyChange?.(false)
    }
  }

  async function loadLatest() {
    if (request.current) return
    request.current = true
    setBusy(true)
    onBusyChange?.(true)
    setLoadError(null)
    try {
      const record = await api(conflictPath)
      if (!Number.isInteger(record.version)) throw new Error('Unable to load the saved version.')
      setLatest(record)
      setError(null)
    } catch (failure) {
      if (mounted.current) onFailure?.(failure)
      setLoadError(failure)
    } finally {
      request.current = false
      setBusy(false)
      if (mounted.current) onBusyChange?.(false)
    }
  }

  const savedFields = latest && Object.fromEntries(
    Object.keys(conflict).filter(field => field !== 'version').map(field => [
      field, field === 'body' ? latest.currentRevision?.body ?? '' : latest[field] ?? null,
    ]),
  )

  return <form onSubmit={submit}>
    <fieldset disabled={busy}>
      {children}
      <button disabled={Boolean(conflict && !latest)}>
        {busy ? 'Working…' : latest ? 'Apply draft to saved version' : label}
      </button>
    </fieldset>
    {error && <p role="alert">{conflict && reloadDraft
      ? 'The saved draft changed. Reload it and review the current creative before confirming submission.'
      : error.message}</p>}
    {conflict && !latest && <button type="button" disabled={busy} onClick={reloadDraft ?? loadLatest}>
      {reloadDraft ? 'Reload current draft' : 'Load saved values'}
    </button>}
    {loadError && <p role="alert">{loadError.message}</p>}
    {latest && <section>
      <h4>Saved values (version {latest.version})</h4>
      <p>Your draft is still in the form. Review the saved values before applying it.</p>
      <dl>{Object.entries(savedFields).map(([field, value]) => <React.Fragment key={field}>
        <dt>{field}</dt><dd><pre>{typeof value === 'string' ? value : JSON.stringify(value)}</pre></dd>
      </React.Fragment>)}</dl>
    </section>}
  </form>
}

export function Field({ name, label, value, multiline, ...props }) {
  const Input = multiline ? 'textarea' : 'input'
  return <label>{label}<Input name={name} defaultValue={value ?? ''} {...props} /></label>
}

function localDate(value) {
  if (!value) return ''
  const date = new Date(value)
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60000)
  return local.toISOString().slice(0, 16)
}

function localInstants(value) {
  if (!value) return []
  const wallTime = Date.parse(value + 'Z')
  const offsets = new Set()
  // Sample both sides of nearby offset transitions, including half-hour changes.
  for (let hour = -36; hour <= 36; hour++) {
    offsets.add(new Date(wallTime + hour * 3600000).getTimezoneOffset())
  }
  return [...offsets].map(offset => new Date(wallTime + offset * 60000))
    .filter(date => Number.isFinite(date.getTime()) && localDate(date) === value)
    .sort((first, second) => first - second)
}

function offsetLabel(date) {
  const offset = -date.getTimezoneOffset()
  const minutes = Math.abs(offset)
  return 'UTC' + (offset < 0 ? '−' : '+') + String(Math.floor(minutes / 60)).padStart(2, '0')
    + ':' + String(minutes % 60).padStart(2, '0')
}

export function Select({ label, name, ...props }) {
  return <label>{label}<select name={name} {...props} /></label>
}

export function DateTimeField({ name, label, value, required }) {
  const [local, setLocal] = useState(() => localDate(value))
  const [choice, setChoice] = useState(() => value ? new Date(value).toISOString().slice(0, 16) + ':00.000Z' : '')
  const options = localInstants(local)
  return <div>
    <label>{label} (local time)
      <input name={name} type="datetime-local" value={local} required={required} onChange={event => {
        setLocal(event.target.value)
        setChoice('')
      }} />
    </label>
    {local && !options.length && <p role="alert">{label} falls in a gap in local time. Choose another time.</p>}
    {options.length > 1 && <Select name={name + 'Offset'} label={'Offset for ' + label.toLowerCase()}
      value={choice} required onChange={event => setChoice(event.target.value)}>
      <option value="">Choose an offset</option>
      {options.map(option => <option key={option.toISOString()} value={option.toISOString()}>
        {offsetLabel(option)}
      </option>)}
    </Select>}
  </div>
}

export function readLocalDate(form, name, original) {
  const local = form.get(name)
  if (!local) return null
  const options = localInstants(local).map(date => date.toISOString())
  if (!options.length) throw new Error('This local time does not exist. Choose another time.')
  const instant = options.length > 1 ? form.get(name + 'Offset') : options[0]
  if (!options.includes(instant)) throw new Error('Choose an offset for the repeated local time.')
  return original && new Date(original).toISOString().slice(0, 16) === instant.slice(0, 16) ? original : instant
}

export function Timestamp({ value }) {
  return value && <time dateTime={value}>{new Date(value).toLocaleString()}</time>
}

export function Board({ label, columns, groupBy, records, selected, select, renderCard }) {
  return <div className="kanban" role="region" aria-label={label} tabIndex={0}>
    {Object.entries(columns).map(([value, title]) => {
      const cards = records.filter(record => record[groupBy] === value)
      return <div className="kanban-column" key={value}>
        <h3>{title}</h3>
        {cards.length > 0 && <ul className="kanban-cards">{cards.map(record => <li key={record.id}>
          <button type="button" className="card-title" aria-pressed={selected === record.id}
            onClick={() => select(record.id)}>{record.title}</button>
          {renderCard(record)}
        </li>)}</ul>}
      </div>
    })}
  </div>
}

export function BoardDetail({ label, close, children }) {
  const panel = useRef(null)
  useEffect(() => { panel.current?.focus() }, [])
  return <div className="board-detail" role="region" aria-label={label} ref={panel} tabIndex={-1}>
    <button type="button" className="secondary" onClick={close}>Close details</button>
    {children}
  </div>
}
