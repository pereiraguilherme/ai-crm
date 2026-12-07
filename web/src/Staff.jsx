import React, { useCallback, useEffect, useRef, useState } from 'react'

const statuses = ['backlog', 'todo', 'in_progress', 'done']
const statusLabel = { backlog: 'Backlog', todo: 'To do', in_progress: 'In progress', done: 'Done' }
const segment = encodeURIComponent

function useApi(getToken, agencyId, userId) {
  const writes = useRef(new Map())
  return useCallback(async (path, { method = 'GET', body, signal } = {}) => {
    let fingerprint, pending
    if (method !== 'GET') {
      fingerprint = JSON.stringify([agencyId, userId, method, path, body])
      pending = writes.current.get(fingerprint)
      if (pending?.conflict) throw pending.conflict
      if (pending?.busy) throw new Error('This change is already being saved.')
      pending ??= { key: crypto.randomUUID() }
      pending.busy = true
      writes.current.set(fingerprint, pending)
    }
    try {
      const token = await getToken()
      const response = await fetch('/api/staff' + path, {
        method, signal, cache: 'no-store',
        headers: {
          Authorization: 'Bearer ' + token,
          ...(pending && { 'Content-Type': 'application/json', 'Idempotency-Key': pending.key }),
        },
        body,
      })
      const data = await response.json().catch(error => {
        if (response.ok) throw error
        return {}
      })
      if (!response.ok) {
        const code = data?.error?.code ?? data?.code ?? data?.error
        const failure = new Error(
          code === 'version_conflict' ? 'This record changed. Load the saved values to review them alongside your draft.' :
          code === 'idempotency_conflict' ? 'This save key belongs to a different request. Check the saved record before submitting a changed draft.' :
          response.status === 404 || response.status === 403 ? 'This record or action is unavailable to your account.' :
          typeof code === 'string' ? code : 'Request failed (' + response.status + ').'
        )
        failure.code = code
        if (pending && code === 'idempotency_conflict') pending.conflict = failure
        throw failure
      }
      if (pending) writes.current.delete(fingerprint)
      return data
    } finally {
      if (pending) pending.busy = false
    }
  }, [getToken, agencyId, userId])
}

function useLoad(api, path, paginate = false) {
  const [attempt, setAttempt] = useState(0)
  const [result, setResult] = useState({})
  const request = useRef(null)

  const load = useCallback(async (cursor, previous = []) => {
    request.current?.abort()
    const controller = new AbortController()
    request.current = controller
    setResult({ path, attempt, loading: true, items: previous, cursor })
    try {
      const url = cursor ? path + (path.includes('?') ? '&' : '?') + new URLSearchParams({ cursor }) : path
      const data = await api(url, { signal: controller.signal })
      if (!controller.signal.aborted) {
        setResult({ path, attempt, data, items: paginate ? [...previous, ...data.items] : [], cursor: data.nextCursor })
      }
    } catch (error) {
      if (!controller.signal.aborted) setResult({ path, attempt, error, items: previous, cursor })
    }
  }, [api, path, paginate, attempt])

  useEffect(() => {
    if (path) load()
    return () => request.current?.abort()
  }, [path, load])

  const current = result.path === path && result.attempt === attempt ? result : { loading: Boolean(path), items: [] }
  return {
    ...current,
    reload: () => setAttempt(value => value + 1),
    more: () => load(current.cursor, current.items),
  }
}

function LoadState({ query }) {
  return <>
    {query.loading && <p role="status">Loading…</p>}
    {query.error && <p role="alert">{query.error.message}</p>}
    {query.error && !query.cursor && <button type="button" onClick={query.reload}>Retry</button>}
    {query.cursor && !query.loading && <button type="button" onClick={query.more}>
      {query.error ? 'Retry next page' : 'Load more'}
    </button>}
  </>
}

function SaveForm({ api, path, method, payload, saved, conflictPath = path, label = 'Save', children }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const [conflict, setConflict] = useState(null)
  const [latest, setLatest] = useState(null)
  const [loadError, setLoadError] = useState(null)
  const request = useRef(false)
  const mounted = useRef(false)
  useEffect(() => {
    mounted.current = true
    return () => { mounted.current = false }
  }, [])

  async function submit(event) {
    event.preventDefault()
    if (request.current || (conflict && !latest)) return
    let draft
    try {
      draft = payload(new FormData(event.currentTarget))
      if (latest) draft.version = latest.version
      request.current = true
      setBusy(true)
      setError(null)
      const record = await api(path, { method, body: JSON.stringify(draft) })
      if (mounted.current) saved(record)
    } catch (failure) {
      setError(failure)
      if (failure.code === 'version_conflict') {
        setConflict(draft)
        setLatest(null)
        setLoadError(null)
      }
    } finally {
      request.current = false
      setBusy(false)
    }
  }

  async function loadLatest() {
    if (request.current) return
    request.current = true
    setBusy(true)
    setLoadError(null)
    try {
      const record = await api(conflictPath)
      if (!Number.isInteger(record.version)) throw new Error('Unable to load the saved version.')
      setLatest(record)
      setError(null)
    } catch (failure) {
      setLoadError(failure)
    } finally {
      request.current = false
      setBusy(false)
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
    {error && <p role="alert">{error.message}</p>}
    {conflict && !latest && <button type="button" disabled={busy} onClick={loadLatest}>Load saved values</button>}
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

function Field({ name, label, value, multiline, ...props }) {
  const Input = multiline ? 'textarea' : 'input'
  return <label>{label}<Input name={name} defaultValue={value ?? ''} {...props} /></label>
}

function Identity({ api, clientId, changed }) {
  const path = '/clients/' + segment(clientId) + '/visual-identity'
  const query = useLoad(api, path)
  const record = query.data
  return <section>
    <h3>Visual identity</h3>
    <LoadState query={query} />
    {record && <SaveForm key={record.version} api={api} path={path} method="PATCH"
      payload={form => ({ version: record.version, visualIdentity: form.get('visualIdentity') })}
      saved={() => { query.reload(); changed?.() }}>
      <Field name="visualIdentity" label="Visual identity" multiline
        value={record.visualIdentity ?? ''} />
    </SaveForm>}
  </section>
}

function Brief({ api, clientId }) {
  const path = '/clients/' + segment(clientId) + '/brief'
  const query = useLoad(api, path)
  const brief = query.data
  return <section>
    <h3>Brief</h3>
    <LoadState query={query} />
    {brief && <>
      {brief.currentRevision && <p>Current revision {brief.currentRevision.number}</p>}
      <SaveForm key={brief.version} api={api} path={path + '/revisions'} method="POST"
        payload={form => ({ body: form.get('body'), version: brief.version })}
        saved={query.reload} conflictPath={path} label="Save new revision">
        <Field name="body" label="Brief text" value={brief.currentRevision?.body} required multiline />
      </SaveForm>
    </>}
  </section>
}

function ClientEditor({ api, id, changed, select }) {
  const path = id ? '/clients/' + segment(id) : '/clients'
  const query = useLoad(api, id ? path : null)
  const record = query.data
  return <section>
    <h3>{id ? 'Client details' : 'New client'}</h3>
    <LoadState query={query} />
    {(!id || record) && <SaveForm key={record?.version} api={api} path={path}
      method={id ? 'PATCH' : 'POST'}
      saved={saved => { changed(); id ? query.reload() : select(saved.id) }}
      payload={form => ({
        name: form.get('name'), details: form.get('details'), ...(id && { version: record.version }),
      })}>
      <Field name="name" label="Name" value={record?.name} required />
      <Field name="details" label="Details" value={record?.details} multiline />
    </SaveForm>}
    {id && <><Identity api={api} clientId={id} changed={query.reload} /><Brief api={api} clientId={id} /></>}
  </section>
}

function Clients({ api }) {
  const [id, setId] = useState(null)
  const list = useLoad(api, '/clients', true)
  return <Split title="Clients" action={<button onClick={() => setId('')}>Add client</button>}
    list={<><RecordList records={list.items} selected={id} select={setId} name={item => item.name} />
      <LoadState query={list} /></>}>
    {id !== null && <ClientEditor key={id} api={api} id={id} changed={list.reload} select={setId} />}
  </Split>
}

function Split({ title, action, list, children }) {
  return <section>
    <header className="row"><h2>{title}</h2>{action}</header>
    <div className="split"><aside>{list}</aside><div>{children}</div></div>
  </section>
}

function RecordList({ records, selected, select, name }) {
  return <ul className="records">{records.map(item => <li key={item.id}>
    <button type="button" aria-pressed={selected === item.id} onClick={() => select(item.id)}>{name(item)}</button>
  </li>)}</ul>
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

function Select({ label, name, ...props }) {
  return <label>{label}<select name={name} {...props} /></label>
}

function StatusOptions() {
  return statuses.map(status => <option key={status} value={status}>{statusLabel[status]}</option>)
}

function TaskForm({ api, task, manager, saved }) {
  const [kind, setKind] = useState(task?.kind ?? 'customer')
  const [clientId, setClientId] = useState(task?.clientId ?? '')
  const [dueLocal, setDueLocal] = useState(() => localDate(task?.dueAt))
  const [dueChoice, setDueChoice] = useState(() => task?.dueAt
    ? new Date(task.dueAt).toISOString().slice(0, 16) + ':00.000Z' : '')
  const dueOptions = localInstants(dueLocal)
  const clients = useLoad(api, manager ? '/clients' : null, true)
  const staff = useLoad(api, manager ? '/members' : null)
  const revisions = useLoad(api, manager && clientId ? '/clients/' + segment(clientId) + '/brief/revisions' : null, true)
  const pinned = task?.clientId === clientId ? task?.briefRevisionId : ''
  const memberItems = staff.data?.items ?? []

  return <>
    {manager && <><LoadState query={clients} /><LoadState query={staff} /><LoadState query={revisions} /></>}
    <SaveForm api={api} path={task ? '/tasks/' + segment(task.id) : '/tasks'}
      method={task ? 'PATCH' : 'POST'} saved={saved}
      label={task ? 'Save task' : 'Create task'}
      payload={form => {
        const values = {
          title: form.get('title'), instructions: form.get('instructions'), status: form.get('status'),
          links: form.get('links').split(/\r?\n/).map(link => link.trim()).filter(Boolean),
          ...(task && { version: task.version }),
        }
        if (manager) {
          if (dueLocal && !dueOptions.length) {
            throw new Error('This local time does not exist. Choose another due time.')
          }
          const due = dueOptions.length > 1 ? form.get('dueOffset') : dueOptions[0]?.toISOString()
          if (dueLocal && !due) throw new Error('Choose an offset for the repeated local time.')
          const originalDue = task?.dueAt
          const unchangedDue = originalDue && due && new Date(originalDue).toISOString().slice(0, 16) === due.slice(0, 16)
          Object.assign(values, {
            kind, clientId, assigneeId: form.get('assigneeId'), briefRevisionId: form.get('briefRevisionId'),
            dueAt: unchangedDue ? originalDue : due ?? null,
          })
        }
        return values
      }}>
      <Field name="title" label="Title" value={task?.title} required />
      <Field name="instructions" label="Instructions" value={task?.instructions} multiline />
      <Select name="status" label="Status" defaultValue={task?.status ?? 'backlog'}><StatusOptions /></Select>
      <Field name="links" label="Links (one URL per line)" value={task?.links?.join('\n')} multiline />
      {manager && <>
        <Select name="kind" label="Kind" value={kind} onChange={event => setKind(event.target.value)}>
          <option value="customer">Customer</option><option value="internal">Internal</option>
        </Select>
        <Select name="clientId" label="Client" value={clientId} required={kind === 'customer'}
          onChange={event => setClientId(event.target.value)}>
          <option value="">No client</option>
          {clientId && !clients.items.some(item => item.id === clientId) &&
            <option value={clientId}>{task?.client?.name ?? clientId}</option>}
          {clients.items.map(item => <option value={item.id} key={item.id}>{item.name}</option>)}
        </Select>
        <Select name="assigneeId" label="Assignee" defaultValue={task?.assigneeId ?? ''}>
          <option value="">Unassigned</option>
          {task?.assigneeId && !memberItems.some(item => item.userId === task.assigneeId) &&
            <option value={task.assigneeId}>{task.assigneeId}</option>}
          {memberItems.map(item => <option value={item.userId} key={item.userId}>{item.userId} ({item.role})</option>)}
        </Select>
        <label>Due date (local time)
          <input name="dueAt" type="datetime-local" value={dueLocal} onChange={event => {
            setDueLocal(event.target.value)
            setDueChoice('')
          }} />
        </label>
        {dueLocal && !dueOptions.length && <p role="alert">This local time does not exist. Choose another due time.</p>}
        {dueOptions.length > 1 && <Select name="dueOffset" label="Offset for repeated local time"
          value={dueChoice} required onChange={event => setDueChoice(event.target.value)}>
          <option value="">Choose an offset</option>
          {dueOptions.map(option => <option key={option.toISOString()} value={option.toISOString()}>
            {offsetLabel(option)}
          </option>)}
        </Select>}
        <Select key={clientId} name="briefRevisionId" label="Brief revision" defaultValue={pinned ?? ''}>
          <option value="">No pinned revision</option>
          {pinned && !revisions.items.some(item => item.id === pinned) && <option value={pinned}>{pinned}</option>}
          {revisions.items.map(item => <option value={item.id} key={item.id}>Revision {item.number}</option>)}
        </Select>
      </>}
    </SaveForm>
  </>
}

function Comments({ api, taskId }) {
  const path = '/tasks/' + segment(taskId) + '/comments'
  const list = useLoad(api, path, true)
  const [posted, setPosted] = useState(0)
  return <section>
    <h3>Comments</h3>
    <ul className="entries">{list.items.map(item => <li key={item.id}>
      <small>{item.authorId} · <Timestamp value={item.createdAt} /></small>
      <p>{item.body}</p>
    </li>)}</ul>
    <LoadState query={list} />
    <SaveForm key={posted} api={api} path={path} method="POST" label="Post comment"
      payload={form => ({ body: form.get('body') })}
      saved={() => { setPosted(value => value + 1); list.reload() }}>
      <Field name="body" label="Comment" multiline required />
    </SaveForm>
  </section>
}

function Timestamp({ value }) {
  return value && <time dateTime={value}>{new Date(value).toLocaleString()}</time>
}

function TaskEditor({ api, id, manager, changed, select }) {
  const query = useLoad(api, id ? '/tasks/' + segment(id) : null)
  const task = query.data
  const [showIdentity, setShowIdentity] = useState(false)
  return <section>
    <h3>{id ? task?.title ?? 'Task' : 'New task'}</h3>
    <LoadState query={query} />
    {task?.client?.name && <p>{task.client.name}</p>}
    {!manager && task?.dueAt && <p>Due <Timestamp value={task.dueAt} /></p>}
    {(!id || task) && <TaskForm key={task?.version} api={api} task={task} manager={manager}
      saved={record => { changed(); id ? query.reload() : select(record.id) }} />}
    {!manager && task?.clientId && <>
      <button type="button" aria-expanded={showIdentity} onClick={() => setShowIdentity(value => !value)}>
        {showIdentity ? 'Hide visual identity' : 'Open visual identity'}
      </button>
      {showIdentity && <Identity key={task.clientId} api={api} clientId={task.clientId} />}
    </>}
    {task && <Comments api={api} taskId={id} />}
  </section>
}

function Tasks({ api, manager }) {
  const [id, setId] = useState(null)
  const [status, setStatus] = useState('')
  const [clientId, setClientId] = useState('')
  const clients = useLoad(api, manager ? '/clients' : null, true)
  const filters = new URLSearchParams()
  if (status) filters.set('status', status)
  if (manager && clientId) filters.set('clientId', clientId)
  const list = useLoad(api, '/tasks' + (filters.size ? '?' + filters : ''), true)
  return <Split title={manager ? 'Tasks' : 'Assigned tasks'}
    action={manager && <button onClick={() => setId('')}>Create task</button>}
    list={<>
      <Select name="filter" label="Filter by status" value={status} onChange={event => setStatus(event.target.value)}>
        <option value="">All statuses</option><StatusOptions />
      </Select>
      {manager && <>
        <Select name="clientFilter" label="Filter by client" value={clientId} onChange={event => setClientId(event.target.value)}>
          <option value="">All clients</option>
          {clients.items.map(client => <option key={client.id} value={client.id}>{client.name}</option>)}
        </Select>
        <LoadState query={clients} />
      </>}
      <RecordList records={list.items} selected={id} select={setId}
        name={task => <><strong>{task.title}</strong><small>
          {[task.client?.name, statusLabel[task.status]].filter(Boolean).join(' · ')}
        </small></>} />
      {list.data && !list.items.length && <p>No tasks found.</p>}
      <LoadState query={list} />
    </>}>
    {id !== null && <TaskEditor key={id} api={api} id={id} manager={manager} changed={list.reload} select={setId} />}
  </Split>
}

function Audit({ api }) {
  const [filters, setFilters] = useState('')
  const list = useLoad(api, '/audit' + (filters ? '?' + filters : ''), true)
  return <section>
    <h2>Audit log</h2>
    <form className="row" onSubmit={event => {
      event.preventDefault()
      const pairs = [...new FormData(event.currentTarget)].filter(([, value]) => value.trim())
      setFilters(new URLSearchParams(pairs).toString())
    }}>
      <Field name="recordType" label="Record type" />
      <Field name="recordId" label="Record ID" />
      <button>Filter</button>
    </form>
    <ul className="entries">{list.items.map(item => <li key={item.id}>
      <strong>{item.operation}</strong>
      <p><Timestamp value={item.createdAt ?? item.timestamp ?? item.at} /></p>
      <details><summary>Entry details</summary><pre>{JSON.stringify(item, null, 2)}</pre></details>
    </li>)}</ul>
    {list.data && !list.items.length && <p>No audit entries found.</p>}
    <LoadState query={list} />
  </section>
}

export default function Staff({ membership, getToken }) {
  const api = useApi(getToken, membership.agencyId, membership.userId)
  const manager = membership.role === 'manager'
  const [tab, setTab] = useState('Tasks')
  return <div className="staff">
    {manager && <nav aria-label="Workspace sections" className="row">
      {['Tasks', 'Clients', 'Audit'].map(name => <button type="button" key={name}
        aria-pressed={tab === name} onClick={() => setTab(name)}>{name}</button>)}
    </nav>}
    {manager && tab === 'Clients' ? <Clients api={api} /> :
      manager && tab === 'Audit' ? <Audit api={api} /> : <Tasks api={api} manager={manager} />}
  </div>
}
