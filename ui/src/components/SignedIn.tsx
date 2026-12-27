"use client"

import { useEffect, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import type { ReactNode } from "react"

import { meQuery } from "@/api/auth"
import { useApiQuery } from "@/api/query"
import { hasHeldPositions, sendHeldPositions } from "@/lib/heldPositions"
import { useAppRouter } from "@/lib/navigation"
import { paths } from "@/lib/routes"

/**
 * The gate in front of every page that needs an account, the reader
 * included: nothing inside renders until /me answers, and a signed-out
 * answer goes to /login with the current URL as `next`.
 *
 * It holds for as long as the page is open. The me query lives in the shared
 * QueryClient, and a 401 on any request empties it (`onSignedOut`), so a
 * session that ends under an open page brings the reader here, and back to
 * the same page once they have signed in.
 */
export function SignedIn({ children }: { children: ReactNode }) {
  const me = useApiQuery(meQuery)
  const router = useAppRouter()
  const signedOut = me.isSuccess && !me.data

  useEffect(() => {
    if (!signedOut) return
    const here = window.location.pathname + window.location.search
    router.replace(paths.login({ next: here }))
  }, [signedOut, router])

  // Only while nobody is known to be here: a reload of /me that fails under
  // an open book is no reason to take the book away.
  if (me.isError && !me.data) {
    return (
      <main className="container mx-auto p-4 pt-16">
        <p className="t-small">
          Could not reach the server.{" "}
          <button
            type="button"
            className="underline"
            onClick={() => void me.refetch()}
          >
            Retry
          </button>
        </p>
      </main>
    )
  }
  // The static prerender and the first client render both land here, so
  // the HTML the export ships and the tree React hydrates agree.
  if (!me.data) return null
  return (
    <HeldPositionsFirst key={me.data.id} userId={me.data.id}>
      {children}
    </HeldPositionsFirst>
  )
}

/**
 * Sends the reading positions the server missed before showing anything: the
 * reader opens a book where the server says it was left. With none held, and
 * that is nearly always, the children render at once.
 */
function HeldPositionsFirst({
  userId,
  children,
}: {
  userId: string
  children: ReactNode
}) {
  const queryClient = useQueryClient()
  const [waiting, setWaiting] = useState(() => hasHeldPositions(userId))
  useEffect(() => {
    if (!waiting) return
    void sendHeldPositions(userId, queryClient).finally(() => setWaiting(false))
  }, [waiting, userId, queryClient])
  return waiting ? null : children
}
