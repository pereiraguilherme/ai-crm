import React, { useEffect, useState } from 'react'
import { Auth0Provider, useAuth0 } from '@auth0/auth0-react'
import Staff from './Staff.jsx'

const { VITE_AUTH0_DOMAIN: domain, VITE_AUTH0_CLIENT_ID: clientId, VITE_AUTH0_AUDIENCE: audience } = import.meta.env
const developmentAuth = import.meta.env.VITE_DEVELOPMENT_AUTH === 'true'

const demoMembership = {
  userId: 'demo-manager',
  agencyId: 'demo-agency',
  role: 'manager',
}

function DevelopmentWorkspace() {
  const getToken = async () => 'local-demo-manager'
  return <section>
    <p>Local demo · Manager</p>
    <Staff membership={demoMembership} getToken={getToken} />
  </section>
}

function Workspace() {
  const { isLoading, isAuthenticated, error, loginWithRedirect, logout, getAccessTokenSilently } = useAuth0()
  const [membership, setMembership] = useState(null)
  const [message, setMessage] = useState('')
  const [lookupAttempt, setLookupAttempt] = useState(0)

  useEffect(() => {
    if (!isAuthenticated) return
    const controller = new AbortController()

    async function loadMembership() {
      try {
        const token = await getAccessTokenSilently()
        if (controller.signal.aborted) return
        const response = await fetch('/api/staff/me', {
          headers: { Authorization: 'Bearer ' + token },
          signal: controller.signal,
        })
        if (response.status === 403) {
          throw new Error('This account has no active agency membership.')
        }
        if (!response.ok) throw new Error('Unable to load your agency membership.')
        const data = await response.json()
        if (!controller.signal.aborted) setMembership(data)
      } catch (failure) {
        if (!controller.signal.aborted) {
          setMessage(failure.message || 'Unable to load your agency membership.')
        }
      }
    }

    loadMembership()
    return () => controller.abort()
  }, [getAccessTokenSilently, isAuthenticated, lookupAttempt])

  if (isLoading) return <p role="status">Checking sign-in…</p>
  if (!isAuthenticated) {
    return (
      <>
        {error && <p role="alert">Sign-in failed. Try again.</p>}
        {message && <p role="alert">{message}</p>}
        <button onClick={() => loginWithRedirect({
          appState: { returnTo: window.location.pathname + window.location.search + window.location.hash },
        }).catch(() => setMessage('Unable to start sign-in. Try again.'))}>
          Sign in
        </button>
      </>
    )
  }

  return (
    <>
      {message && <p role="alert">{message}</p>}
      {message && !membership && (
        <button onClick={() => {
          setMessage('')
          setLookupAttempt(attempt => attempt + 1)
        }}>Retry membership lookup</button>
      )}
      {!membership && !message && <p role="status">Loading agency membership…</p>}
      {membership && (
        <dl>
          <dt>Agency</dt><dd>{membership.agencyId}</dd>
          <dt>Role</dt><dd>{membership.role}</dd>
        </dl>
      )}
      <button onClick={() => logout({ logoutParams: { returnTo: window.location.origin } })
        .catch(() => setMessage('Unable to sign out. Try again.'))}>Sign out</button>
      {membership && <Staff membership={membership} getToken={getAccessTokenSilently} />}
    </>
  )
}

export default function StaffWorkspace() {
  return <main>
    <h1>Agency Workspace</h1>
    {developmentAuth ? <DevelopmentWorkspace /> : domain && clientId && audience ? (
      <Auth0Provider domain={domain} clientId={clientId}
        authorizationParams={{ audience, redirect_uri: window.location.origin }}>
        <Workspace />
      </Auth0Provider>
    ) : <p>Configure Auth0 to sign in to the workspace.</p>}
  </main>
}
