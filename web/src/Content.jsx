import React, { useRef, useState } from 'react'
import {
  Board, BoardDetail, DateTimeField, Field, LoadState, SaveForm, Select, Timestamp,
  readLocalDate, segment, useLoad,
} from './StaffUI.jsx'

const stages = {
  draft: 'Draft',
  in_review: 'In review',
  changes_requested: 'Changes requested',
  approved: 'Approved',
  scheduled: 'Scheduled',
  published: 'Published',
}
const layouts = { feed: 'Feed', carousel: 'Carousel', reel: 'Reel', story: 'Story' }
const actions = {
  edit: 'Edit draft',
  stage: 'Move card',
  versions: 'Submit version',
  publication: 'Record publication',
}
const creativeFields = ['title', 'caption', 'layout', 'aspectRatio', 'media']

function Deadlines({ content }) {
  return <div className="date-fields">
    <DateTimeField name="approvalDueAt" label="Approval deadline" value={content?.approvalDueAt} required />
    <DateTimeField name="publishingDueAt" label="Publishing deadline" value={content?.publishingDueAt} required />
  </div>
}

function readDeadlines(form, content) {
  const approvalDueAt = readLocalDate(form, 'approvalDueAt', content?.approvalDueAt)
  const publishingDueAt = readLocalDate(form, 'publishingDueAt', content?.publishingDueAt)
  if (!approvalDueAt || !publishingDueAt) throw new Error('Enter both deadlines.')
  if (Date.parse(publishingDueAt) < Date.parse(approvalDueAt)) {
    throw new Error('The publishing deadline must be on or after the approval deadline.')
  }
  return { approvalDueAt, publishingDueAt }
}

function NewContent({ api, clients, saved }) {
  return <section>
    <h3>New content</h3>
    <LoadState query={clients} />
    <SaveForm api={api} path="/content" method="POST" label="Create content" saved={saved}
      payload={form => ({
        clientId: form.get('clientId'), title: form.get('title'), ...readDeadlines(form),
      })}>
      <Select label="Client" name="clientId" required defaultValue="">
        <option value="" disabled>Choose a client</option>
        {clients.items.map(client => <option key={client.id} value={client.id}>{client.name}</option>)}
      </Select>
      <Field name="title" label="Title" required />
      <Deadlines />
    </SaveForm>
  </section>
}

function MediaFields({ media }) {
  const [rows, setRows] = useState(() => media.map((file, key) => ({ file, key })))
  const nextKey = useRef(rows.length)

  function move(index, offset) {
    setRows(current => {
      const ordered = [...current]
      const [row] = ordered.splice(index, 1)
      ordered.splice(index + offset, 0, row)
      return ordered
    })
  }

  return <fieldset className="media-fields">
    <legend>Drive media</legend>
    <p>Copy the file ID from the Drive link (for example, <code>FILE_ID</code> in <code>/file/d/FILE_ID/view</code>).
      Enter the exact source version for that file. Arrange carousel files in display order.</p>
    {rows.map(({ file, key }, index) => <fieldset className="media-row" key={key}>
      <legend>Media {index + 1}</legend>
      <Field label="Name" name="mediaName" value={file.name} />
      <Field label="Drive file ID" name="driveFileId" value={file.driveFileId} required />
      <Field label="Drive version" name="driveVersion" value={file.driveVersion} required />
      <div className="row">
        <button type="button" className="secondary" disabled={index === 0} onClick={() => move(index, -1)}
          aria-label={'Move media ' + (index + 1) + ' up'}>Move up</button>
        <button type="button" className="secondary" disabled={index === rows.length - 1} onClick={() => move(index, 1)}
          aria-label={'Move media ' + (index + 1) + ' down'}>Move down</button>
        <button type="button" className="secondary" onClick={() => setRows(current => current.filter(row => row.key !== key))}
          aria-label={'Remove media ' + (index + 1)}>Remove</button>
      </div>
    </fieldset>)}
    <button type="button" className="secondary" onClick={() => {
      const row = { file: {}, key: nextKey.current++ }
      setRows(current => [...current, row])
    }}>Add media</button>
  </fieldset>
}

function readDraft(form) {
  const layout = form.get('layout')
  const names = form.getAll('mediaName')
  const versions = form.getAll('driveVersion')
  return {
    title: form.get('title'),
    caption: form.get('caption'),
    ...(layout && { layout }),
    aspectRatio: form.get('aspectRatio'),
    media: form.getAll('driveFileId').map((id, index) => ({
      driveFileId: id.trim(), driveVersion: versions[index].trim(), name: names[index].trim(),
    })),
  }
}

function CreativeDetails({ creative, showTitle }) {
  return <dl className="creative-details">
    {showTitle && <><dt>Title</dt><dd>{creative.title}</dd></>}
    <dt>Caption</dt><dd className="preserve-lines">{creative.caption || '—'}</dd>
    <dt>Layout</dt><dd>{layouts[creative.layout] ?? '—'}</dd>
    <dt>Aspect ratio</dt><dd>{creative.aspectRatio || '—'}</dd>
    <dt>Drive media</dt>
    <dd>{creative.media?.length ? <ol>{creative.media.map((file, index) => <li key={index}>
      {file.name && <strong>{file.name} </strong>}
      {file.driveFileId} · Version {file.driveVersion}
    </li>)}</ol> : '—'}</dd>
  </dl>
}

function Versions({ api, path, submittedVersionId }) {
  const list = useLoad(api, path + '/versions', true)
  return <section>
    <h4>Submitted versions</h4>
    {list.data && !list.items.length && <p>No versions submitted.</p>}
    <ul className="entries">{list.items.map(version => <li key={version.id}>
      <details>
        <summary><Timestamp value={version.createdAt} /> · {version.authorId}
          {version.id === submittedVersionId && ' · Latest submission'}
        </summary>
        <CreativeDetails creative={version.creative} showTitle />
      </details>
    </li>)}</ul>
    <LoadState query={list} />
  </section>
}

function ContentEditAction({ action, content, manager, api, path, saved, onBusyChange }) {
  const properties = { api, method: 'PATCH', conflictPath: path, onBusyChange, saved }
  const { version } = content

  if (action === 'edit') return <SaveForm {...properties} path={path} label="Save draft"
    payload={form => ({
      version, ...readDraft(form), ...(manager && readDeadlines(form, content)),
    })}>
    <Field name="title" label="Title" value={content.title} required />
    <Field name="caption" label="Caption" value={content.caption} multiline />
    <div className="date-fields">
      <Select label="Layout" name="layout" defaultValue={content.layout ?? ''}>
        <option value="" disabled>Choose a layout</option>
        {Object.entries(layouts).map(([value, label]) => <option value={value} key={value}>{label}</option>)}
      </Select>
      <Field label="Aspect ratio" name="aspectRatio" value={content.aspectRatio} placeholder="4:5"
        pattern="[1-9][0-9]{0,3}:[1-9][0-9]{0,3}" title="Enter a width-to-height ratio, such as 4:5." required />
    </div>
    <MediaFields media={content.media ?? []} />
    {manager && <Deadlines content={content} />}
  </SaveForm>

  if (action === 'stage') return <SaveForm {...properties} path={path + '/stage'} label="Move content"
    payload={form => ({ version, stage: form.get('stage') })}>
    <Select label="Stage" name="stage" defaultValue={content.stage}>
      {Object.entries(stages).map(([value, label]) => <option value={value} key={value}>{label}</option>)}
    </Select>
  </SaveForm>

  if (action === 'versions' && !content.media?.length) {
    return <p>Add at least one Drive media reference to the draft before submitting.</p>
  }
  if (action === 'versions') return <SaveForm {...properties} path={path + '/versions'} method="POST"
    label="Submit saved draft" conflictFields={[...creativeFields, 'submittedVersionId']}
    payload={() => ({ version })} />

  if (action === 'publication' && manager) return <SaveForm {...properties} path={path + '/publication'}
    label="Save publication time" payload={form => {
      const publishedAt = readLocalDate(form, 'publishedAt', content.publishedAt)
      if (!publishedAt) throw new Error('Enter the publication time.')
      return { version, publishedAt }
    }}>
    <DateTimeField name="publishedAt" label="Published at" value={content.publishedAt} required />
  </SaveForm>
}

function ContentEditor({ api, manager, id, clientNames, changed }) {
  const path = '/content/' + segment(id)
  const query = useLoad(api, path)
  const content = query.data
  const [action, setAction] = useState(null)
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')
  return <section>
    <h3>{content?.title ?? 'Content details'}</h3>
    <LoadState query={query} />
    {message && <p role="status">{message}</p>}
    {content && <>
      <dl className="content-metadata">
        <div><dt>Client</dt><dd>{clientNames.get(content.clientId) ?? content.clientId}</dd></div>
        <div><dt>Stage</dt><dd>{stages[content.stage]}</dd></div>
        <div><dt>Approval deadline</dt><dd><Timestamp value={content.approvalDueAt} /></dd></div>
        <div><dt>Publishing deadline</dt><dd><Timestamp value={content.publishingDueAt} /></dd></div>
        <div><dt>Published at</dt><dd>{content.publishedAt ? <Timestamp value={content.publishedAt} /> : '—'}</dd></div>
      </dl>
      <div className="row content-actions" role="group" aria-label="Content actions">
        {Object.entries(actions).filter(([name]) => manager || name !== 'publication').map(([name, label]) =>
          <button type="button" className="secondary" key={name} aria-pressed={action === name} disabled={busy}
            onClick={() => {
              setAction(action === name ? null : name)
              setMessage('')
            }}>{label}</button>
        )}
      </div>
      {action !== 'edit' && <CreativeDetails creative={content} />}
      {action && <ContentEditAction key={action} action={action} content={content} manager={manager}
        api={api} path={path} onBusyChange={setBusy} saved={result => {
          setMessage(result.submittedVersion ? 'Version submitted.' : 'Content updated.')
          setAction(null)
          query.reload()
          changed()
        }} />}
      <Versions key={content.submittedVersionId ?? ''} api={api} path={path}
        submittedVersionId={content.submittedVersionId} />
    </>}
  </section>
}

export default function ContentBoard({ api, manager, id, select }) {
  const list = useLoad(api, '/content', true)
  const clients = useLoad(api, manager ? '/clients' : null, true)
  const clientNames = new Map(clients.items.map(client => [client.id, client.name]))
  return <section>
    <header className="row">
      <h2>Content board</h2>
      {manager && <button type="button" onClick={() => select('')}>Create content</button>}
    </header>
    <Board label="Content Kanban" columns={stages} groupBy="stage" records={list.items}
      selected={id} select={select} renderCard={content => <>
        <span>{clientNames.get(content.clientId) ?? content.clientId}</span>
        <dl className="card-dates">
          <dt>Approval due</dt><dd><Timestamp value={content.approvalDueAt} /></dd>
          <dt>Publishing due</dt><dd><Timestamp value={content.publishingDueAt} /></dd>
        </dl>
      </>} />
    {list.data && !list.items.length && <p>No content found.</p>}
    <LoadState query={list} />
    {id !== null && <BoardDetail key={id} label="Content details" close={() => select(null)}>
      {id ? <ContentEditor api={api} id={id} manager={manager} clientNames={clientNames} changed={list.reload} /> :
        manager && <NewContent api={api} clients={clients} saved={record => {
          list.reload()
          select(record.id)
        }} />}
    </BoardDetail>}
  </section>
}
