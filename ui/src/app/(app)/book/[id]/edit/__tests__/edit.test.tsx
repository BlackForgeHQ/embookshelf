// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { bookQueryKey } from "@/api/books"
import MetadataEditor from "@/app/(app)/book/[id]/edit/page"

// The edit route over a stubbed server: what a save sends, and what it
// leaves alone. Which fields changed is book-form's own test.

vi.mock("@/hooks/useRoute", () => ({ useRouteId: () => "b1" }))
const router = { push: vi.fn(), replace: vi.fn() }
vi.mock("next/navigation", () => ({ useRouter: () => router }))

const stored = {
  id: "b1",
  title: "Dune",
  author: "Frank Herbert",
  year: 1999,
  publishDate: "1999-05-01",
  genres: ["SF"],
  moods: [],
  tags: [],
  shelves: [],
  hasCover: false,
}

async function edit(over: Record<string, unknown> = {}) {
  const book = { ...stored, ...over }
  const sent: Array<unknown> = []
  const server = { down: false }
  vi.stubGlobal("fetch", (_: RequestInfo | URL, init?: RequestInit) => {
    if (server.down) return Promise.reject(new TypeError("offline"))
    if (init?.method === "PATCH") sent.push(JSON.parse(String(init.body)))
    return Promise.resolve(
      new Response(JSON.stringify({ book }), {
        headers: { "content-type": "application/json" },
      })
    )
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <MetadataEditor />
    </QueryClientProvider>
  )
  await screen.findByDisplayValue("Dune")
  return { sent, client, server }
}

const type = (from: string, to: string) =>
  fireEvent.change(screen.getByDisplayValue(from), { target: { value: to } })
const save = () => fireEvent.click(screen.getAllByText("Save changes")[0]!)

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

describe("saving", () => {
  // The publish date used to go along unchanged, and the server takes the
  // year from it: the edit was undone and looked saved.
  it("sends the year and nothing else", async () => {
    const { sent } = await edit()
    type("1999", "2005")
    save()
    await waitFor(() => expect(sent).toEqual([{ year: 2005 }]))
    await waitFor(() => expect(router.push).toHaveBeenCalled())
  })

  it("keeps what somebody else changed while the form was open", async () => {
    const { sent, client } = await edit()
    type("Dune", "Dune, Retitled")
    act(() => {
      client.setQueryData(bookQueryKey("b1"), { ...stored, author: "F. Herbert" })
    })
    expect(await screen.findByDisplayValue("F. Herbert")).toBeTruthy()
    expect(screen.getByDisplayValue("Dune, Retitled")).toBeTruthy()
    save()
    await waitFor(() => expect(sent).toEqual([{ title: "Dune, Retitled" }]))
  })

  // An import can store an ISBN this form would not accept.
  it("is not refused over a field the user did not touch", async () => {
    const { sent } = await edit({ isbn: "978-0" })
    type("Dune", "Dune, Retitled")
    save()
    await waitFor(() => expect(sent).toEqual([{ title: "Dune, Retitled" }]))
  })

  it("is refused over one they did, until it is corrected", async () => {
    const { sent } = await edit()
    type("1999", "19")
    save()
    expect(screen.getByRole("alert").textContent).toBe(
      "Year must be a 4-digit number."
    )
    type("19", "1965")
    expect(screen.queryByRole("alert")).toBeNull()
    save()
    await waitFor(() => expect(sent).toEqual([{ year: 1965 }]))
  })
})

it("keeps the draft when a refetch fails", async () => {
  const { client, server } = await edit()
  type("Dune", "Dune, Retitled")
  server.down = true
  await act(async () => {
    await client.refetchQueries({ queryKey: bookQueryKey("b1") })
    // The page hears of it a tick later.
    await new Promise((r) => setTimeout(r, 0))
  })
  expect(client.getQueryState(bookQueryKey("b1"))?.status).toBe("error")
  expect(screen.getByDisplayValue("Dune, Retitled")).toBeTruthy()
})

it("discards back to the stored book", async () => {
  await edit()
  type("Dune", "Dune, Retitled")
  expect(screen.getByText("1 unsaved change")).toBeTruthy()
  fireEvent.click(screen.getByText("Discard"))
  expect(screen.getByDisplayValue("Dune")).toBeTruthy()
  expect(screen.getByText("No changes")).toBeTruthy()
})
