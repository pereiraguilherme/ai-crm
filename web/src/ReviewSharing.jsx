import React, { useEffect, useRef, useState } from 'react'
import { LoadState, Select, Timestamp, segment, useLoad } from './StaffUI.jsx'
import { expiryDeadline } from './serverClock.js'

const shareErrors = {
  preparation_not_ready: 'Prepare the previews again before sharing.',
  review_conflict: 'At least one selected piece is already in an active review. Select that review for replacement or deselect the piece.',
}

function ShareSelection({ preparation, titles, candidates, busy, refreshing, share }) {
  const [selection, setSelection] = useState(null)
  const [replacement, setReplacement] = useState('')
  const ready = preparation.pieces.filter(piece => piece.status === 'ready')
  const selected = selection ?? new Set(ready.map(piece => piece.versionId))
  const versionIds = ready.filter(piece => selected.has(piece.versionId)).map(piece => piece.versionId).sort()
  const validReplacement = !replacement || candidates.some(review => review.id === replacement)

  return <form onSubmit={async event => {
    event.preventDefault()
    if (refreshing || !versionIds.length || !validReplacement) return
    if (await share(preparation.id, versionIds, replacement)) setReplacement('')
  }}>
    <fieldset disabled={busy}>
      <fieldset className="content-picker">
        <legend>Ready pieces to share</legend>
        <div className="content-picker-options">
          {ready.map(piece => <label key={piece.versionId}>
            <input type="checkbox" checked={selected.has(piece.versionId)} onChange={event => {
              const next = new Set(selected)
              if (event.target.checked) next.add(piece.versionId)
              else next.delete(piece.versionId)
              setSelection(next)
            }} />
            {titles.get(piece.versionId) ?? piece.contentId}
          </label>)}
        </div>
      </fieldset>
      {(candidates.length > 0 || replacement) && <Select label="Replace an active review" name="replacement"
        value={replacement} onChange={event => setReplacement(event.target.value)}>
        <option value="">Create a new review link</option>
        {!validReplacement && <option value={replacement} disabled>Selected review is no longer active</option>}
        {candidates.map(review => <option value={review.id} key={review.id}>
          {review.id} · expires {new Date(review.expiresAt).toLocaleString()}
        </option>)}
      </Select>}
      {replacement && validReplacement && <p>The earlier link will close when the replacement is created.</p>}
      <button disabled={refreshing || !versionIds.length || !validReplacement}>
        {busy ? 'Sharing…' : replacement ? 'Replace review link' : 'Share selected pieces'}
      </button>
    </fieldset>
  </form>
}

function ReviewLink({ api, review, titles, autoLoad, onInactive }) {
  const [requested, setRequested] = useState(false)
  const query = useLoad(api, autoLoad || requested ? '/reviews/' + segment(review.id) + '/link' : null)
  const [copyStatus, setCopyStatus] = useState('')
  const unavailable = query.error?.status === 410

  useEffect(() => {
    if (unavailable) onInactive(review.id)
  }, [unavailable, onInactive, review.id])

  return <li>
    <strong>Review {review.id}</strong>
    <div>Expires <Timestamp value={review.expiresAt} /></div>
    {review.pieces?.length > 0 && <div>{review.pieces.map(piece =>
      titles?.get(piece.versionId) ?? piece.title ?? piece.contentId ?? piece.versionId ?? piece).join(', ')}</div>}
    {!(autoLoad || requested) && <button type="button" className="secondary" onClick={() => setRequested(true)}>
      Get review link
    </button>}
    <LoadState query={query} />
    {query.data?.url && <div className="row">
      <label className="review-link-field">Customer link
        <input readOnly value={query.data.url} onFocus={event => event.target.select()} />
      </label>
      <button type="button" className="secondary" onClick={async () => {
        try {
          await navigator.clipboard.writeText(query.data.url)
          setCopyStatus('Copied.')
        } catch {
          setCopyStatus('Select the customer link to copy it.')
        }
      }}>Copy link</button>
      {copyStatus && <span role="status">{copyStatus}</span>}
    </div>}
  </li>
}

export default function ReviewSharing({ api, clientId, preparation, titles, onShared }) {
  const reviews = useLoad(api, '/reviews?' + new URLSearchParams({ clientId }), true)
  const [created, setCreated] = useState(new Map())
  const [inactive, setInactive] = useState(new Set())
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [, updateTime] = useState(0)
  const writing = useRef(false)
  const merged = new Map([...created.values(), ...reviews.items].map(review => [review.id, review]))
  const now = performance.now()
  const active = []
  let nextExpiry = Infinity
  for (const review of merged.values()) {
    if (review.clientId !== clientId || !review.active || inactive.has(review.id)) continue
    const deadline = expiryDeadline(review.expiresAt, reviews.clockOffset ?? created.get(review.id)?.clockOffset)
    if (deadline <= now) continue
    active.push(review)
    if (Number.isFinite(deadline)) nextExpiry = Math.min(nextExpiry, deadline)
  }

  useEffect(() => {
    if (!Number.isFinite(nextExpiry)) return
    const timer = setTimeout(() => updateTime(value => value + 1), Math.max(0, nextExpiry - performance.now()))
    return () => clearTimeout(timer)
  }, [nextExpiry])

  async function share(preparationId, versionIds, replaceReviewId) {
    if (writing.current) return
    writing.current = true
    setBusy(true)
    setError('')
    setNotice('')
    try {
      const { record, clockOffset, acknowledge } = await api('/reviews', {
        method: 'POST',
        body: JSON.stringify({ preparationId, versionIds, ...(replaceReviewId && { replaceReviewId }) }),
      })
      setCreated(current => new Map(current).set(record.id, { ...record, clockOffset, active: true }))
      if (replaceReviewId) setInactive(current => new Set(current).add(replaceReviewId))
      setNotice(replaceReviewId ? 'Replacement review created.' : 'Customer review created.')
      acknowledge()
      onShared()
      return true
    } catch (failure) {
      if (failure.status === 410 && replaceReviewId && failure.code !== 'preparation_expired') {
        setInactive(current => new Set(current).add(replaceReviewId))
        reviews.reload()
        setError('The selected review is no longer active. Your pieces are still selected. Choose another active review or share a new link.')
        return true
      }
      setError(failure.status === 410
        ? 'This preparation expired. Prepare the previews again before sharing.'
        : 'Could not share the selected pieces. ' + (shareErrors[failure.code] ?? failure.message))
    } finally {
      writing.current = false
      setBusy(false)
    }
  }

  const canShare = ['ready', 'partial'].includes(preparation?.status)
    && preparation.pieces.some(piece => piece.status === 'ready')
  return <section aria-label="Customer reviews">
    <h4>Customer reviews</h4>
    {canShare && <ShareSelection key={preparation.id} preparation={preparation} titles={titles}
      busy={busy} refreshing={reviews.loading} candidates={active} share={share} />}
    {error && <p role="alert">{error}</p>}
    {notice && <p role="status">{notice}</p>}
    <LoadState query={reviews} />
    {active.length > 0 && <ul className="entries" aria-label="Active reviews">
      {active.map(review => <ReviewLink key={review.id} review={review} api={api} titles={titles}
        autoLoad={created.has(review.id)} onInactive={id => setInactive(current =>
          current.has(id) ? current : new Set(current).add(id))} />)}
    </ul>}
    {reviews.data && !active.length && <p>No active reviews for this client.</p>}
  </section>
}
