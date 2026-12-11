import React, { useCallback, useEffect, useState } from 'react'
import ContentBoard from './Content.jsx'
import Dashboard from './Dashboard.jsx'
import { StaffPreviewQueue } from './PreviewQueue.jsx'
import {
  Board, BoardDetail, DateTimeField, Field, LoadState, SaveForm, Select, Timestamp,
  readLocalDate, segment, useApi, useLoad,
} from './StaffUI.jsx'

const statuses = ['backlog', 'todo', 'in_progress', 'done']
const statusLabel = { backlog: 'Backlog', todo: 'To do', in_progress: 'In progress', done: 'Done' }
const views = { dashboard: 'Dashboard', tasks: 'Tasks', content: 'Content', clients: 'Clients', audit: 'Audit' }

function readRoute() {
  const params = new URLSearchParams(window.location.search)
  return { view: params.get('view') ?? 'tasks', id: params.get('id') }
}

function workspaceUrl(view, id = null) {
  const url = new URL(window.location.href)
  if (view === 'tasks' && id === null) url.searchParams.delete('view')
  else url.searchParams.set('view', view)
  if (id === null) url.searchParams.delete('id')
  else url.searchParams.set('id', id)
  return url.href
}

function useWorkspaceRoute() {
  const [route, setRoute] = useState(readRoute)
  useEffect(() => {
    const restore = () => setRoute(readRoute())
    window.addEventListener('popstate', restore)
    return () => window.removeEventListener('popstate', restore)
  }, [])

  function navigate(view, id = null, { replace = false } = {}) {
    const url = workspaceUrl(view, id)
    if (url === window.location.href) return
    const update = replace ? 'replaceState' : 'pushState'
    window.history[update](window.history.state, '', url)
    setRoute(readRoute())
  }
  return [route, navigate]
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

function StatusOptions() {
  return statuses.map(status => <option key={status} value={status}>{statusLabel[status]}</option>)
}

function ContentPicker({ api, clientId, selected }) {
  const catalog = useLoad(api, '/content?' + new URLSearchParams({ clientId }), true)
  const options = new Map(selected.map(id => [id, id]))
  for (const item of catalog.items) options.set(item.id, item.title)
  return <fieldset className="content-picker">
    <legend>Linked content</legend>
    {options.size > 0 && <div className="content-picker-options">
      {[...options].map(([id, title]) => <label key={id}>
        <input type="checkbox" name="contentIds" value={id} defaultChecked={selected.includes(id)} />
        {title}
      </label>)}
    </div>}
    {catalog.data && !options.size && <p>No content available to link.</p>}
    <LoadState query={catalog} />
  </fieldset>
}

function TaskForm({ api, task, manager, saved }) {
  const [kind, setKind] = useState(task?.kind ?? 'customer')
  const [clientId, setClientId] = useState(task?.clientId ?? '')
  const [assigneeId, setAssigneeId] = useState(task?.assigneeId ?? '')
  const [briefRevisionId, setBriefRevisionId] = useState(task?.briefRevisionId ?? '')
  const clients = useLoad(api, manager ? '/clients' : null, true)
  const staff = useLoad(api, manager ? '/members' : null)
  const revisions = useLoad(api, manager && clientId ? '/clients/' + segment(clientId) + '/brief/revisions' : null, true)
  const memberItems = staff.data?.items ?? []

  function changeClient(nextClientId) {
    if (nextClientId === clientId) return
    setClientId(nextClientId)
    setBriefRevisionId('')
  }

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
          Object.assign(values, {
            kind, clientId, assigneeId, briefRevisionId,
            dueAt: readLocalDate(form, 'dueAt', task?.dueAt),
            contentIds: form.getAll('contentIds'),
          })
        }
        return values
      }}>
      <Field name="title" label="Title" value={task?.title} required />
      <Field name="instructions" label="Instructions" value={task?.instructions} multiline />
      <Select name="status" label="Status" defaultValue={task?.status ?? 'backlog'}><StatusOptions /></Select>
      <Field name="links" label="Links (one URL per line)" value={task?.links?.join('\n')} multiline />
      {manager && <>
        <Select name="kind" label="Kind" value={kind} onChange={event => {
          setKind(event.target.value)
          if (event.target.value === 'internal') changeClient('')
        }}>
          <option value="customer">Customer</option><option value="internal">Internal</option>
        </Select>
        {kind === 'customer' && <Select name="clientId" label="Client" value={clientId} required
          onChange={event => changeClient(event.target.value)}>
          <option value="">No client</option>
          {clientId && !clients.items.some(item => item.id === clientId) &&
            <option value={clientId}>{task?.client?.name ?? clientId}</option>}
          {clients.items.map(item => <option value={item.id} key={item.id}>{item.name}</option>)}
        </Select>}
        <Select name="assigneeId" label="Assignee" value={assigneeId}
          onChange={event => setAssigneeId(event.target.value)}>
          <option value="">Unassigned</option>
          {assigneeId && !memberItems.some(item => item.userId === assigneeId) &&
            <option key={assigneeId} value={assigneeId}>{assigneeId}</option>}
          {memberItems.map(item => <option value={item.userId} key={item.userId}>{item.userId} ({item.role})</option>)}
        </Select>
        <DateTimeField name="dueAt" label="Due date" value={task?.dueAt} />
        <Select name="briefRevisionId" label="Brief revision" value={briefRevisionId}
          onChange={event => setBriefRevisionId(event.target.value)}>
          <option value="">No pinned revision</option>
          {briefRevisionId && !revisions.items.some(item => item.id === briefRevisionId) &&
            <option key={briefRevisionId} value={briefRevisionId}>{briefRevisionId}</option>}
          {revisions.items.map(item => <option value={item.id} key={item.id}>Revision {item.number}</option>)}
        </Select>
        {clientId && <ContentPicker key={clientId} api={api} clientId={clientId}
          selected={task?.clientId === clientId ? task.contentIds ?? [] : []} />}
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

function LinkedContent({ task, catalog, openContent }) {
  if (!task.contentIds?.length) return null
  return <ul className="content-links" aria-label="Linked content">
    {task.contentIds.map(id => <li key={id}>
      <button type="button" className="secondary" onClick={() => openContent(id)}>
        {catalog.items.find(item => item.id === id)?.title ?? 'Content ' + id}
      </button>
    </li>)}
  </ul>
}

function TaskEditor({ api, id, manager, catalog, openContent, select }) {
  const query = useLoad(api, id ? '/tasks/' + segment(id) : null)
  const task = query.data
  const [showIdentity, setShowIdentity] = useState(false)
  return <section>
    <h3>{id ? task?.title ?? 'Task' : 'New task'}</h3>
    <LoadState query={query} />
    {task?.client?.name && <p>{task.client.name}</p>}
    {!manager && task?.dueAt && <p>Due <Timestamp value={task.dueAt} /></p>}
    {task && <LinkedContent task={task} catalog={catalog} openContent={openContent} />}
    {(!id || task) && <TaskForm key={task?.version} api={api} task={task} manager={manager}
      saved={record => { id ? query.reload() : select(record.id, { replace: true }) }} />}
    {!manager && task?.clientId && <>
      <button type="button" aria-expanded={showIdentity} onClick={() => setShowIdentity(value => !value)}>
        {showIdentity ? 'Hide visual identity' : 'Open visual identity'}
      </button>
      {showIdentity && <Identity key={task.clientId} api={api} clientId={task.clientId} />}
    </>}
    {task && <Comments api={api} taskId={id} />}
  </section>
}

function Tasks({ api, manager, id, setId, openContent, refresh }) {
  const [status, setStatus] = useState('')
  const [clientId, setClientId] = useState('')
  const clients = useLoad(api, manager ? '/clients' : null, true)
  const filters = new URLSearchParams()
  if (status) filters.set('status', status)
  if (manager && clientId) filters.set('clientId', clientId)
  const list = useLoad(api, '/tasks' + (filters.size ? '?' + filters : ''), true, refresh)
  const hasLinkedContent = list.items.some(task => task.contentIds?.length)
  const catalog = useLoad(api, hasLinkedContent ? '/content' : null, true)
  return <section>
    <header className="row">
      <h2>{manager ? 'Task Kanban' : 'My tasks'}</h2>
      {manager && <button type="button" onClick={() => setId('')}>Create task</button>}
    </header>
    <div className="row board-filters">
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
    </div>
    <Board label="Task Kanban" columns={statusLabel} groupBy="status" records={list.items}
      selected={id} select={setId} renderCard={task => <>
        <span>{task.client?.name ?? 'Internal'}</span>
        {task.assigneeId && manager && <span>{task.assigneeId}</span>}
        {task.dueAt && <span>Due <Timestamp value={task.dueAt} /></span>}
        <LinkedContent task={task} catalog={catalog} openContent={openContent} />
      </>} />
    {list.data && !list.items.length && <p>No tasks found.</p>}
    <LoadState query={list} />
    {id !== null && <BoardDetail key={id} label="Task details" close={() => setId(null)}>
      <TaskEditor api={api} id={id} manager={manager} catalog={catalog} openContent={openContent} select={setId} />
    </BoardDetail>}
  </section>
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
  const [taskRefresh, setTaskRefresh] = useState(0)
  const [contentRefresh, setContentRefresh] = useState(0)
  const [clientRefresh, setClientRefresh] = useState(0)
  const changed = useCallback(path => {
    if (/^\/tasks(?:\/[^/]+)?$/.test(path)) setTaskRefresh(value => value + 1)
    if (/^\/content(?:\/|$)/.test(path)) setContentRefresh(value => value + 1)
    if (/^\/clients(?:\/[^/]+)?$/.test(path)) setClientRefresh(value => value + 1)
  }, [])
  const api = useApi(getToken, membership.agencyId, membership.userId, changed)
  const manager = membership.role === 'manager'
  const [route, navigate] = useWorkspaceRoute()
  const tabs = manager ? Object.keys(views) : ['tasks', 'content']
  const view = tabs.includes(route.view) ? route.view : 'tasks'
  const dashboardVisible = view === 'dashboard'
  const workspace = membership.agencyId + ':' + membership.userId
  const [dashboardVisitedBy, setDashboardVisitedBy] = useState(null)
  useEffect(() => {
    if (dashboardVisible) setDashboardVisitedBy(workspace)
  }, [dashboardVisible, workspace])

  const id = route.view === view && (manager || route.id !== '') ? route.id : null
  return <div className="staff">
    <nav aria-label="Workspace sections" className="row">
      {tabs.map(name => <button type="button" key={name}
        aria-pressed={view === name} onClick={() => { if (view !== name) navigate(name) }}>{views[name]}</button>)}
    </nav>
    {manager && <StaffPreviewQueue key={workspace} api={api}
      visible={view === 'content'} refresh={contentRefresh} onShared={() => setContentRefresh(value => value + 1)} />}
    {manager && (dashboardVisible || dashboardVisitedBy === workspace) &&
      <div key={'dashboard:' + workspace} hidden={!dashboardVisible}>
        <Dashboard api={api} recordUrl={workspaceUrl} navigate={navigate}
          refresh={taskRefresh + contentRefresh} clientRefresh={clientRefresh} />
      </div>}
    {dashboardVisible ? null :
      view === 'clients' ? <Clients api={api} /> :
      view === 'audit' ? <Audit api={api} /> :
      view === 'content' ? <ContentBoard api={api} manager={manager} id={id} refresh={contentRefresh}
        select={(nextId, options) => navigate('content', nextId, options)} /> :
      <Tasks api={api} manager={manager} id={id} refresh={taskRefresh}
        setId={(nextId, options) => navigate('tasks', nextId, options)} openContent={id => navigate('content', id)} />}
  </div>
}
