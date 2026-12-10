import React, { useEffect, useRef, useState } from 'react'
import { expiryDeadline, serverClockOffset } from './serverClock.js'

const outcomes = { approved: 'Approved', changes_requested: 'Changes requested' }
const layouts = { feed: 'Feed post', carousel: 'Carousel', reel: 'Reel', story: 'Story' }

async function request(path, { body, signal } = {}) {
  const response = await fetch(path, {
    mode: 'same-origin',
    credentials: 'same-origin',
    redirect: 'error',
    cache: 'no-store',
    signal,
    ...(body && { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }),
  })
  if (!response.ok) throw Object.assign(new Error('Review request failed.'), { status: response.status })
  return response
}

function reviewSecret(hash) {
  if (!hash) return ''
  const fragment = hash.slice(1)
  if (fragment.startsWith('secret=')) return new URLSearchParams(fragment).get('secret')
  return decodeURIComponent(fragment)
}

function mediaURL(value) {
  try {
    const url = new URL(value, window.location.origin)
    if (['http:', 'https:'].includes(url.protocol) && url.origin === window.location.origin) return url.href
  } catch {
    // Treat malformed URLs as unavailable media.
  }
  return null
}

function PreviewAsset({ asset, title, position, aspectRatio, checkAccess }) {
  const [failed, setFailed] = useState(false)
  const url = asset && mediaURL(asset.url)
  const video = asset?.mime.startsWith('video/')
  const image = asset?.mime.startsWith('image/')
  const ratio = /^\d+:\d+$/.test(aspectRatio) ? aspectRatio.replace(':', ' / ') : undefined

  function mediaFailed() {
    setFailed(true)
    void checkAccess()
  }

  if (!url || (!video && !image)) return <p>Preview unavailable.</p>
  return <div className="review-media" style={{ '--preview-ratio': ratio }}>
    {failed ? <div role="status">This preview could not load.{' '}
      <button type="button" className="secondary" onClick={() => setFailed(false)}>Retry preview</button>
    </div> : video ? <video crossOrigin="anonymous" src={url} controls playsInline preload="metadata" aria-label={title} onError={mediaFailed} />
      : <img crossOrigin="anonymous" src={url} alt={position ? title + ' · slide ' + position : title}
        loading="lazy" onError={mediaFailed} />}
  </div>
}

function PiecePreview({ piece, checkAccess }) {
  const [slide, setSlide] = useState(0)
  const count = piece.assets.length
  return <>
    <PreviewAsset key={slide} asset={piece.assets[slide]} title={piece.title}
      position={count > 1 ? slide + 1 : null} aspectRatio={piece.aspectRatio} checkAccess={checkAccess} />
    {count > 1 && <div className="review-carousel" role="group" aria-label={'Slides for ' + piece.title}>
      <button type="button" className="secondary" disabled={slide === 0}
        onClick={() => setSlide(slide - 1)}>Previous</button>
      <span aria-live="polite">Slide {slide + 1} of {count}</span>
      <button type="button" className="secondary" disabled={slide === count - 1}
        onClick={() => setSlide(slide + 1)}>Next</button>
    </div>}
  </>
}

function PieceDecision({ piece, save }) {
  const [requestingChanges, setRequestingChanges] = useState(false)
  const [feedback, setFeedback] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')
  const writing = useRef(false)

  async function submit(outcome) {
    if (writing.current) return
    writing.current = true
    setSubmitting(true)
    setError('')
    try {
      const note = feedback.trim()
      await save(piece.contentId, { outcome, ...(outcome === 'changes_requested' && note && { feedback: note }) })
    } catch (failure) {
      setError(failure.status === 409 ? 'A decision is already on file. Reload the review to see it.'
        : 'Could not save your decision. Try again.')
    } finally {
      writing.current = false
      setSubmitting(false)
    }
  }

  if (piece.decision) return <div className="review-decision" role="status">
    <strong>{outcomes[piece.decision.outcome]}</strong>
    {piece.decision.feedback && <p className="preserve-lines">{piece.decision.feedback}</p>}
  </div>

  return <form className="review-decision" onSubmit={event => {
    event.preventDefault()
    if (requestingChanges) void submit('changes_requested')
  }}>
    <fieldset disabled={submitting}>
      {requestingChanges && <label>Feedback (optional)
        <textarea value={feedback} onChange={event => setFeedback(event.target.value)} />
      </label>}
      <div className="row">
        {requestingChanges ? <>
          <button>Send change request</button>
          <button type="button" className="secondary" onClick={() => setRequestingChanges(false)}>Cancel</button>
        </> : <>
          <button type="button" onClick={() => submit('approved')}>Approve</button>
          <button type="button" className="secondary" onClick={() => setRequestingChanges(true)}>Request changes</button>
        </>}
        {submitting && <span role="status">Saving…</span>}
      </div>
    </fieldset>
    {error && <p role="alert">{error}</p>}
  </form>
}

function accessIssue(error) {
  if (error.status === 410) return 'closed'
  if ([400, 401, 403, 404].includes(error.status)) return 'invalid'
  return 'error'
}

export default function CustomerReview({ reviewId }) {
  const path = '/api/review/' + reviewId
  const [attempt, setAttempt] = useState(0)
  const [view, setView] = useState({ status: 'loading' })

  useEffect(() => {
    document.title = 'Customer review'
    const controller = new AbortController()
    const { signal } = controller

    async function load() {
      setView({ status: 'loading' })
      try {
        const hash = window.location.hash
        const secret = reviewSecret(hash)
        if (secret) {
          await request(path + '/session', { body: { secret }, signal })
          if (signal.aborted) return
          const { pathname, search } = window.location
          window.history.replaceState(window.history.state, '', pathname + search)
        }
        const response = await request(path, { signal })
        const receivedAt = performance.now()
        const review = await response.json()
        if (signal.aborted) return
        const clockOffset = serverClockOffset(review.serverTime, response.headers.get('Date'), receivedAt)
        const deadline = expiryDeadline(review.expiresAt, clockOffset)
        setView(deadline <= performance.now() ? { status: 'closed' } : { status: 'ready', review, deadline })
      } catch (error) {
        if (!signal.aborted) setView({ status: accessIssue(error) })
      }
    }

    void load()
    return () => controller.abort()
  }, [path, attempt])

  const deadline = view.deadline
  useEffect(() => {
    if (!Number.isFinite(deadline)) return
    const timer = setTimeout(() => setView({ status: 'closed' }), Math.max(0, deadline - performance.now()))
    return () => clearTimeout(timer)
  }, [deadline])

  async function checkAccess() {
    try {
      const response = await request(path)
      return await response.json()
    } catch (error) {
      const status = accessIssue(error)
      if (status !== 'error') setView({ status })
    }
  }

  function showDecision(contentId, decision) {
    setView(current => current.status === 'ready' ? {
      ...current,
      review: {
        ...current.review,
        pieces: current.review.pieces.map(piece => piece.contentId === contentId ? { ...piece, decision } : piece),
      },
    } : current)
  }

  async function saveDecision(contentId, decision) {
    try {
      await request(path + '/decisions/' + encodeURIComponent(contentId), { body: decision })
      showDecision(contentId, decision)
    } catch (error) {
      const status = accessIssue(error)
      if (status === 'closed' || error.status === 401 || error.status === 403) {
        setView({ status })
        return
      }
      if (error.status === 409) {
        const latest = await checkAccess()
        const saved = latest?.pieces.find(piece => piece.contentId === contentId)?.decision
        if (saved) {
          showDecision(contentId, saved)
          return
        }
      }
      throw error
    }
  }

  return <main className="customer-review">
    <header className="review-heading">
      <h1>Customer review</h1>
      {view.status === 'ready' && <p>Link expires <time dateTime={view.review.expiresAt}>
        {new Date(view.review.expiresAt).toLocaleString()}
      </time></p>}
    </header>
    {view.status === 'loading' && <p role="status">Loading review…</p>}
    {view.status === 'closed' && <p role="alert">This review link has expired or been replaced. Ask your agency contact for a new link.</p>}
    {view.status === 'invalid' && <p role="alert">This review is unavailable. Open the original link from your agency contact.</p>}
    {view.status === 'error' && <>
      <p role="alert">Could not load this review.</p>
      <button type="button" onClick={() => setAttempt(value => value + 1)}>Try again</button>
    </>}
    {view.status === 'ready' && view.review.pieces.map(piece =>
      <article className="review-piece" key={piece.versionId}>
        <header>
          <h2>{piece.title}</h2>
          {(piece.layout || piece.aspectRatio) && <p>{[layouts[piece.layout], piece.aspectRatio].filter(Boolean).join(' · ')}</p>}
        </header>
        <PiecePreview piece={piece} checkAccess={checkAccess} />
        {piece.caption && <p className="review-caption preserve-lines">{piece.caption}</p>}
        <PieceDecision piece={piece} save={saveDecision} />
      </article>)}
    {view.status === 'ready' && !view.review.pieces.length && <p>No pieces to review.</p>}
  </main>
}
