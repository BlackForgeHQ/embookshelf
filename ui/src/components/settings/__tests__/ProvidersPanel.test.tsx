// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, expect, it, vi } from "vitest"

import { ProvidersPanel } from "@/components/settings/ProvidersPanel"

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

type Row = { id: string; priority: number | null }

/** The order the server's own chain runs in: ranked first, then the catalog's. */
const chain = (rows: Array<Row>) =>
  [...rows]
    .sort((a, b) => (a.priority ?? Infinity) - (b.priority ?? Infinity) || 0)
    .map((r) => r.id)
    .join(" ")

// Swapping two priorities moves nothing when they are equal, and an unranked
// row has none to swap: it borrowed its position, which another row might
// already hold.
it.each([
  ["nothing ranked", [null, null, null], 2, "a c b"],
  ["a tie", [0, 0, 0], 1, "b a c"],
  ["one ranked past the end", [null, null, 7], 1, "a c b"],
  ["already in order", [0, 1, 2], 2, "a c b"],
])("moves a provider up one place with %s", async (_, priorities, row, want) => {
  const rows: Array<Row> = ["a", "b", "c"].map((id, i) => ({ id, priority: priorities[i]! }))
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal("fetch", (input: string, init?: RequestInit) => {
    if (init?.method === "PATCH") {
      const id = input.split("/").at(-1)
      Object.assign(rows.find((r) => r.id === id)!, JSON.parse(String(init.body)))
    }
    const providers = rows.map((r) => ({ ...r, name: r.id, enabled: true, configFields: [] }))
    return Promise.resolve(Response.json(input.endsWith("/metadata") ? { autoEnrich: false } : { providers }))
  })
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <ProvidersPanel />
    </QueryClientProvider>
  )

  fireEvent.click((await screen.findAllByRole("button", { name: "Move up" }))[row]!)

  await waitFor(() => expect(chain(rows)).toBe(want))
  // And it stays there: nothing still on its way undoes it.
  await new Promise((r) => setTimeout(r, 20))
  expect(chain(rows)).toBe(want)
})
