import type { QueryClient } from "@tanstack/react-query"

import type { ApiError } from "@/api/client"
import { updateProgress } from "@/api/books"
import { bookChanged } from "@/api/facts"

// Reading positions the server has not taken: the session had ended, or the
// server could not be reached. They wait in this browser, per user, and go
// out again when that user next opens the app (<SignedIn>).
type HeldPosition = {
  progress: number
  token: string
  /** When the reader was there, by this browser's clock. */
  at: number
}

const PREFIX = "embookshelf:position:"
const keyOf = (userId: string, bookId: string) =>
  `${PREFIX}${userId}:${bookId}`

function read(key: string): HeldPosition | null {
  try {
    return JSON.parse(localStorage.getItem(key) ?? "null") as HeldPosition | null
  } catch {
    return null
  }
}

/** Keeps a position, unless a later one in the same book is kept already. */
export function holdPosition(userId: string, bookId: string, p: HeldPosition) {
  const key = keyOf(userId, bookId)
  if ((read(key)?.at ?? 0) > p.at) return
  try {
    localStorage.setItem(key, JSON.stringify(p))
  } catch {
    // Storage is full or off: the position is lost, as it would have been.
  }
}

/** The server has a position from `at`, so nothing older needs to wait. */
export function dropPosition(userId: string, bookId: string, at: number) {
  const key = keyOf(userId, bookId)
  const held = read(key)
  if (held && held.at <= at) localStorage.removeItem(key)
}

function heldKeys(userId: string): Array<string> {
  const mine = keyOf(userId, "")
  try {
    return Object.keys(localStorage).filter((k) => k.startsWith(mine))
  } catch {
    return []
  }
}

export const hasHeldPositions = (userId: string) => heldKeys(userId).length > 0

/** Whether asking again later could end differently. */
export const worthHolding = (err: ApiError) =>
  !(err.status >= 400 && err.status < 500) || err.status === 401

/** Sends what is held for this user. What still cannot be sent stays. */
export async function sendHeldPositions(userId: string, client: QueryClient) {
  await Promise.all(
    heldKeys(userId).map(async (key) => {
      const bookId = key.slice(keyOf(userId, "").length)
      const held = read(key)
      if (held) {
        const ageSeconds = Math.max(1, (Date.now() - held.at) / 1000)
        try {
          await updateProgress(bookId, held.progress, held.token, ageSeconds)
        } catch (err) {
          if (worthHolding(err as ApiError)) return
        }
        for (const queryKey of bookChanged(bookId))
          void client.invalidateQueries({ queryKey })
      }
      localStorage.removeItem(key)
    })
  )
}
