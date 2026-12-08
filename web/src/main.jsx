import React, { lazy, Suspense } from 'react'
import { createRoot } from 'react-dom/client'
import CustomerReview from './CustomerReview.jsx'
import './styles.css'

const StaffWorkspace = lazy(() => import('./StaffWorkspace.jsx'))
const reviewRoute = /^\/review\/([^/]+)\/?$/.exec(window.location.pathname)

createRoot(document.getElementById('root')).render(
  reviewRoute ? <CustomerReview reviewId={reviewRoute[1]} /> :
    <Suspense fallback={<main><p role="status">Loading workspace…</p></main>}>
      <StaffWorkspace />
    </Suspense>,
)
