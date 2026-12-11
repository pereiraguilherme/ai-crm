import React, { useEffect, useRef, useState } from 'react'
import { Field, LoadState, Select, Timestamp, useLoad } from './StaffUI.jsx'

const taskStatuses = { backlog: 'Backlog', todo: 'To do', in_progress: 'In progress', done: 'Done' }
const deliveryStatuses = { pending: 'Pending', overdue: 'Overdue', on_time: 'On time', late: 'Late' }
const metrics = {
  tasks: { label: 'Tasks by status', statuses: taskStatuses, view: 'tasks', dueLabel: 'Due date' },
  approval: { label: 'Approval', statuses: deliveryStatuses, view: 'content', dueLabel: 'Approval deadline' },
  publication: { label: 'Publication', statuses: deliveryStatuses, view: 'content', dueLabel: 'Publishing deadline' },
}

function DashboardFilters({ clients, timeZone, changeFilters }) {
  const [start, setStart] = useState('')
  const [client, setClient] = useState(null)

  function apply(event) {
    event.preventDefault()
    changeFilters([...new FormData(event.currentTarget)].filter(([, value]) => value))
  }

  return <form className="dashboard-filters" onSubmit={apply} onReset={() => {
    setStart('')
    setClient(null)
    changeFilters([['mode', 'due']])
  }}>
    <div className="dashboard-filter-fields">
      <Select name="clientId" label="Client" value={client?.id ?? ''} onChange={event => {
        const { value, selectedOptions } = event.currentTarget
        setClient(value ? { id: value, name: selectedOptions[0].textContent } : null)
      }}>
        <option value="">All clients</option>
        {client && !clients.items.some(item => item.id === client.id) &&
          <option value={client.id}>{client.name}</option>}
        {clients.items.map(client => <option key={client.id} value={client.id}>{client.name}</option>)}
      </Select>
      <Select name="mode" label="Date mode" defaultValue="due">
        <option value="due">Due in period</option>
        <option value="completed">Completed in period</option>
      </Select>
      <Field name="start" label="Start date" type="date"
        onChange={event => setStart(event.target.value)} />
      <Field name="end" label="End date" type="date" min={start || undefined} />
    </div>
    <div className="row">
      <button type="submit">Apply filters</button>
      <button type="reset" className="secondary">Reset</button>
      <small className="dashboard-time-zone">Time zone · {timeZone}</small>
    </div>
    {(clients.loading || clients.error || clients.cursor) && <div className="row dashboard-client-options" role="group" aria-label="Client options">
      <span>Client options</span><LoadState query={clients} />
    </div>}
  </form>
}

function StatusChart({ metric, counts, selection, select }) {
  const { label, statuses } = metrics[metric]
  const max = Math.max(1, ...Object.keys(statuses).map(status => counts?.[status] ?? 0))

  return <section className="dashboard-panel dashboard-chart" aria-labelledby={'dashboard-chart-' + metric}>
    <h3 id={'dashboard-chart-' + metric}>{label}</h3>
    <ul role="list">
      {Object.entries(statuses).map(([status, name]) => {
        const count = counts?.[status] ?? 0
        return <li key={status}>
          <button type="button" className="dashboard-count"
            aria-label={label + ', ' + name + ', ' + count}
            aria-pressed={selection?.metric === metric && selection.status === status}
            aria-controls={selection ? 'dashboard-drilldown' : undefined}
            onClick={() => select({ metric, status })}>
            <span>{name}</span>
            <strong>{count}</strong>
            <span className="dashboard-bar" aria-hidden="true">
              <span style={{ width: (count / max * 100) + '%' }} />
            </span>
          </button>
        </li>
      })}
    </ul>
  </section>
}

function DashboardRecords({ api, filters, asOf, selection, clients, recordUrl, navigate }) {
  const { metric, status } = selection
  const { label, statuses, view, dueLabel } = metrics[metric]
  const params = new URLSearchParams(filters)
  params.set('metric', metric)
  params.set('status', status)
  params.set('asOf', asOf)
  const records = useLoad(api, '/dashboard/records?' + params, true)
  const heading = useRef(null)

  useEffect(() => { heading.current?.focus() }, [])

  return <section className="dashboard-panel dashboard-drilldown" id="dashboard-drilldown"
    aria-labelledby="dashboard-records-heading">
    <h3 id="dashboard-records-heading" ref={heading} tabIndex={-1}>{label} · {statuses[status]}</h3>
    {records.items.length > 0 && <ul className="entries dashboard-records">
      {records.items.map(record => <li key={record.id}>
        <a href={recordUrl(view, record.id)} onClick={event => {
          if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
          event.preventDefault()
          navigate(view, record.id)
        }}>{record.title}</a>
        <span className="dashboard-record-client">
          {record.clientId ? clients.find(client => client.id === record.clientId)?.name ?? record.clientId : 'Internal'}
        </span>
        <dl>
          <div><dt>{dueLabel}</dt><dd>{record.dueAt ? <Timestamp value={record.dueAt} /> : '—'}</dd></div>
          <div><dt>Completed</dt><dd>{record.completedAt ? <Timestamp value={record.completedAt} /> : '—'}</dd></div>
        </dl>
      </li>)}
    </ul>}
    {records.data && !records.items.length && <p role="status">No matching records.</p>}
    <LoadState query={records} />
  </section>
}

function DashboardSummary({ api, filters, summary, clients, recordUrl, navigate }) {
  const [selection, setSelection] = useState(null)
  return <>
    <div className="dashboard-summary">
      <small>As of <Timestamp value={summary.asOf} /></small>
      <div className="dashboard-charts">
        {Object.keys(metrics).map(metric => <StatusChart key={metric} metric={metric}
          counts={summary[metric]} selection={selection} select={setSelection} />)}
      </div>
    </div>
    {selection && <DashboardRecords key={selection.metric + ':' + selection.status}
      api={api} filters={filters} asOf={summary.asOf} selection={selection} clients={clients.items}
      recordUrl={recordUrl} navigate={navigate} />}
  </>
}

export default function Dashboard({ api, recordUrl, navigate, refresh, clientRefresh }) {
  const [timeZone] = useState(() => Intl.DateTimeFormat().resolvedOptions().timeZone)
  const [filters, setFilters] = useState(() => new URLSearchParams({ mode: 'due', timeZone }).toString())
  const clients = useLoad(api, '/clients', true, clientRefresh)
  const summary = useLoad(api, '/dashboard?' + filters, false, refresh)

  function changeFilters(entries) {
    const params = new URLSearchParams(entries)
    params.set('timeZone', timeZone)
    setFilters(params.toString())
  }

  return <section className="manager-dashboard">
    <h2>Dashboard</h2>
    <DashboardFilters clients={clients} timeZone={timeZone} changeFilters={changeFilters} />
    <LoadState query={summary} />
    {summary.data && <DashboardSummary key={filters + ':' + summary.data.asOf}
      api={api} filters={filters} summary={summary.data} clients={clients}
      recordUrl={recordUrl} navigate={navigate} />}
  </section>
}
