import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"

import type { ApiError } from "@/api/client"
import type { ApiMutation } from "@/api/mutation"
import { useApiMutation } from "@/api/mutation"
import type { ApiQuery } from "@/api/query"
import { apiQueryOptions } from "@/api/query"

// The settings-draft module.
//
// Every admin settings panel repeats the same five moves: fetch the row,
// copy it into local form state, re-copy it when a new payload lands,
// submit it, and hold whatever a connection test returned. Written out
// per panel, each move drifts — eight panels grew four different shapes
// for write-only secrets and four different loading states, and the same
// four-line comment justifying the hydrate effect was pasted five times.
// A comment that appears five times is a module that was never written.
//
// This module owns the whole lifecycle. Panels supply a shape, a query,
// a save mutation, and the form body; they never write a hydrate effect,
// never decide what an empty secret means, and never track dirtiness.
//
// Three invariants live here, and nowhere else:
//
//   1. A refetch must not clobber in-flight edits. A settings query
//      refetches on invalidation, on remount, and after any mutation
//      that lists it in `invalidates`. The payload it brings back is
//      authoritative only while the admin has not started typing —
//      afterwards the draft wins until it is saved or reverted.
//
//   2. An untouched secret field submits empty, and empty means *keep*.
//      The server never sends a stored secret back, so a field the admin
//      did not touch has nothing to submit. Sending anything other than
//      "" would either invent a value or clear a working credential.
//      Clearing is a separate, explicit act — see `clear()`.
//
//   3. A save that landed is the truth until the server says otherwise.
//      The payload in the cache is older than what was just saved, so it
//      must not come back into the form: the next save would send it. And
//      only what was submitted has been saved: anything typed while the
//      request was on its way is still an edit.
//
// `useSettingsDraft.test.tsx` tests all three.

// ---------------------------------------------------------------------------
// Write-only secrets
// ---------------------------------------------------------------------------

// SecretField is what a panel binds a password input to. `value` is only
// ever what the admin typed this session — there is nothing else to show,
// because the stored secret is unreadable by design (ADR-0010).
export type SecretField = {
  value: string
  // True once the admin typed into the field or asked to clear it. The
  // difference between "" and untouched is the difference between an
  // admin who erased their own typing and one who never looked.
  touched: boolean
  // True when the admin explicitly asked to drop the stored secret.
  cleared: boolean
  set: (v: string) => void
  clear: () => void
}

// SecretSubmission is the read side, handed to `toPayload`. It is the only
// place that encodes the keep/clear contract the settings handlers share
// (`resolveSecret` in internal/handler/settings.go): a non-empty value
// wins; an empty value with the set-flag still true keeps the stored
// secret; an empty value with the flag false clears it.
export type SecretSubmission = {
  // The string to submit for `name`. Empty means keep — never clear.
  value: (name: string) => string
  touched: (name: string) => boolean
  cleared: (name: string) => boolean
  // The set-flag to submit alongside `value`, given whether the server
  // currently holds one. Answers "will a secret be stored after this
  // save?", which is the question the flag actually encodes.
  stillSet: (name: string, storedNow: boolean) => boolean
}

type SecretCell = {
  value: string
  touched: boolean
  cleared: boolean
  // Whether the server holds one, known from a save that landed since the
  // last payload. Absent when the payload's own flag is still current.
  stored?: boolean
}

const UNTOUCHED: SecretCell = { value: "", touched: false, cleared: false }

// ---------------------------------------------------------------------------
// The draft core
// ---------------------------------------------------------------------------

export type Draft<TData> = {
  // True until the first payload has been copied in. A panel renders its
  // header and `PanelLoading` while this holds.
  loading: boolean
  value: TData
  // What the server last told us, for panels that need to compare (e.g.
  // "stored" badges read from here, not from the draft).
  server: TData | undefined
  set: (next: TData | ((prev: TData) => TData)) => void
  patch: <TKey extends keyof TData>(key: TKey, value: TData[TKey]) => void
  dirty: boolean
  revert: () => void
  secret: (name: string) => SecretField
  secrets: SecretSubmission
  // submit marks the current draft as sent and returns the function to call
  // when the save lands. What was sent is then the server's truth, and the
  // next payload is free to hydrate again. A refused save calls nothing,
  // and everything typed stays for a retry.
  submit: () => () => void
}

// sameShape compares two payloads by their JSON encoding. These are plain
// settings DTOs built by spreading the server's own object, so key order
// is stable and a structural compare is exactly the right notion of
// "the admin changed nothing".
function sameShape(a: unknown, b: unknown): boolean {
  return a === b || JSON.stringify(a) === JSON.stringify(b)
}

// useDraft is the source-agnostic core: hydrate-while-pristine, dirtiness,
// and secret drafts over any `source` that arrives asynchronously. Used
// directly by panels whose payload is a prop rather than their own query
// (a provider row inside the providers list), and by `useSettingsDraft`
// for everything else.
//
// `initial` is read on the first render and by `revert` before any payload
// has landed; keep it a module-level constant so it does not change
// identity between renders.
//
// `receivedAt` is when `source` arrived, for a source that knows. A server
// that turns a saved value back into the one it had before sends a payload
// equal to the old one, and the cache hands out the same object for it: only
// the time says it is an answer to the save.
export function useDraft<TData>(
  source: TData | undefined,
  initial: TData,
  receivedAt?: number
): Draft<TData> {
  const [value, setValue] = useState<TData>(initial)
  // baseline is what the server last had, as far as we know: the payload the
  // draft was last hydrated from, or the save that landed since. Undefined
  // until the first one, which is also what `loading` means.
  const [baseline, setBaseline] = useState<TData | undefined>(undefined)
  // seen is the last payload there is nothing left to take from: hydrated,
  // or older than a save that landed.
  const [seen, setSeen] = useState<{ source?: TData; receivedAt?: number }>({})
  const [cells, setCells] = useState<Record<string, SecretCell>>({})

  const receivedAtRef = useRef(receivedAt)
  receivedAtRef.current = receivedAt

  const secretsTouched = useMemo(
    () => Object.values(cells).some((c) => c.touched),
    [cells]
  )
  const dirty =
    (baseline !== undefined && !sameShape(value, baseline)) || secretsTouched

  // Invariant 1 is enforced here and only here. A pristine draft tracks
  // the server, so a panel left open still sees another admin's save; a
  // dirty one ignores every payload until it is saved or reverted. The
  // effect re-runs when `dirty` falls, so the newest payload lands the
  // moment the draft stops being in flight rather than being lost.
  useEffect(() => {
    if (source === undefined) return
    if (source === seen.source && receivedAt === seen.receivedAt) return
    if (baseline !== undefined && dirty) return
    setValue(source)
    setBaseline(source)
    setSeen({ source, receivedAt })
    setCells({})
  }, [source, receivedAt, seen, baseline, dirty])

  const set = useCallback((next: TData | ((prev: TData) => TData)) => {
    setValue((prev) =>
      typeof next === "function" ? (next as (p: TData) => TData)(prev) : next
    )
  }, [])

  const patch = useCallback(
    <TKey extends keyof TData>(key: TKey, v: TData[TKey]) => {
      setValue((prev) => ({ ...prev, [key]: v }))
    },
    []
  )

  const revert = useCallback(() => {
    setValue((prev) => baseline ?? prev)
    setCells({})
  }, [baseline])

  const submit = useCallback(
    () => () => {
      setBaseline(value)
      // The source as it was on submit: one that has changed since may be
      // the answer to this very save.
      setSeen({ source, receivedAt: receivedAtRef.current })
      setCells((now) => {
        const next = { ...now }
        for (const [name, sent] of Object.entries(cells)) {
          // Typed again since: the new text has not been saved.
          if (now[name] !== sent || !sent.touched) continue
          const stored = sent.cleared ? false : sent.value !== "" || sent.stored
          next[name] = { ...UNTOUCHED, stored }
        }
        return next
      })
    },
    [value, source, cells]
  )

  const secret = useCallback(
    (name: string): SecretField => {
      const cell = cells[name] ?? UNTOUCHED
      return {
        value: cell.value,
        touched: cell.touched,
        cleared: cell.cleared,
        set: (v: string) =>
          setCells((prev) => ({
            ...prev,
            [name]: { ...prev[name], value: v, touched: true, cleared: false },
          })),
        clear: () =>
          setCells((prev) => ({
            ...prev,
            [name]: { ...prev[name], value: "", touched: true, cleared: true },
          })),
      }
    },
    [cells]
  )

  const secrets = useMemo<SecretSubmission>(() => {
    const cell = (name: string) => cells[name] ?? UNTOUCHED
    return {
      // Invariant 2. An untouched field has no value of its own, so it
      // submits "" — which the server reads as keep. There is deliberately
      // no branch that turns "untouched" into anything else.
      value: (name) => cell(name).value,
      touched: (name) => cell(name).touched,
      cleared: (name) => cell(name).cleared,
      stillSet: (name, storedNow) => {
        const c = cell(name)
        if (c.cleared) return false
        return c.value !== "" || (c.stored ?? storedNow)
      },
    }
  }, [cells])

  return {
    loading: baseline === undefined,
    value,
    server: baseline,
    set,
    patch,
    dirty,
    revert,
    secret,
    secrets,
    submit,
  }
}

// ---------------------------------------------------------------------------
// The query-backed panel entry point
// ---------------------------------------------------------------------------

export type SettingsDraft<TData> = Draft<TData> & {
  save: () => void
  saving: boolean
}

export type SettingsDraftOptions<TData, TPayload, TResult> = {
  // The settings row's query spec, whole — not key and fn taken apart.
  // Six panels used to pass `queryKey: xQuery.key, queryFn: xQuery.fn`,
  // and anything the spec declared beyond the pair (staleTime, retry)
  // was silently dropped because this hook rebuilt the options by hand
  // (#353). apiQueryOptions is the one reading of a spec.
  query: ApiQuery<TData>
  // The shape rendered before the first payload lands. Keep it a module
  // constant; it doubles as the "not configured yet" baseline.
  initial: TData
  save: ApiMutation<TPayload, TResult>
  // toPayload is where a panel's own submit shape lives — folding secret
  // drafts back in, re-serialising a textarea into a list, and so on. It
  // is called with the current draft, never with stale state.
  toPayload: (value: TData, secrets: SecretSubmission) => TPayload
  successToast?: string
  // What a failed save says. Panels whose endpoint answers with an error
  // code pass a reader of it; the rest fall through to useApiMutation's
  // default, which is the server's own message.
  errorToast?: (err: ApiError) => string
  onSaved?: (result: TResult) => void
}

// useSettingsDraft wires a settings query and a save mutation onto the
// draft core. Note that reading `data` here is what makes the panel
// re-render on a refetch at all — which is the point: the invariant is
// defended deliberately rather than by whichever property the panel
// happened to touch during render.
export function useSettingsDraft<TData, TPayload, TResult>(
  opts: SettingsDraftOptions<TData, TPayload, TResult>
): SettingsDraft<TData> {
  const query = useQuery(apiQueryOptions(opts.query))
  const draft = useDraft(query.data, opts.initial, query.dataUpdatedAt)

  // One save at a time: `saving` holds the button while it is on its way.
  const landed = useRef<() => void>(undefined)

  const saveMut = useApiMutation(opts.save, {
    successToast: opts.successToast,
    errorToast: opts.errorToast,
    onSuccess: (result) => {
      // Before the invalidated query comes back: the refetch is then free
      // to hydrate, and the panel converges on what the server actually
      // stored rather than on what was typed.
      landed.current?.()
      opts.onSaved?.(result)
    },
  })

  return {
    ...draft,
    // A failed GET is not a permanent "Loading…": the panel falls back to
    // `initial` and lets the admin write a configuration from scratch,
    // which is what an instance with no row stored looks like anyway.
    loading: draft.loading && !query.isError,
    save: () => {
      landed.current = draft.submit()
      saveMut.mutate(opts.toPayload(draft.value, draft.secrets))
    },
    saving: saveMut.isPending,
  }
}
