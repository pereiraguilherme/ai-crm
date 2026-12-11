export function serverClockOffset(serverTime, dateHeader, receivedAt) {
  const bodyTime = Date.parse(serverTime)
  const timestamp = Number.isFinite(bodyTime) ? bodyTime : Date.parse(dateHeader)
  if (Number.isFinite(timestamp)) return timestamp - receivedAt
}

export function expiryDeadline(expiresAt, clockOffset) {
  return Date.parse(expiresAt) - clockOffset
}
