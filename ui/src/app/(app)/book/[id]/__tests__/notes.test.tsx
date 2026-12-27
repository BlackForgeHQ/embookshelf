// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react"
import { afterEach, expect, it, vi } from "vitest"

import BookDetail from "../page"

vi.mock("@/hooks/useRoute", () => ({ useRouteId: () => "b1" }))
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
}))

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

// The box was emptied as the note was sent, and a refusal then had nothing
// to be put right.
it("keeps a note in its box until it is saved", async () => {
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} })
  let answer: (r: Response) => void = () => undefined
  vi.stubGlobal("fetch", (url: string, init?: RequestInit) => {
    if (init?.method === "POST")
      return new Promise<Response>((resolve) => (answer = resolve))
    if (url.endsWith("/books/b1"))
      return Promise.resolve(
        Response.json({
          book: {
            id: "b1", title: "T", author: "A", format: "EPUB", progress: 0,
            rating: 0, genres: [], moods: [], tags: [], shelves: [],
            files: [], hasCover: false, addedAt: "2026-01-01T00:00:00Z",
          },
        })
      )
    if (url.includes("/annotations"))
      return Promise.resolve(Response.json({ annotations: [] }))
    return Promise.resolve(Response.json({ error: "no" }, { status: 404 }))
  })
  render(
    <QueryClientProvider
      client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}
    >
      <BookDetail />
    </QueryClientProvider>
  )
  fireEvent.mouseDown(await screen.findByRole("tab", { name: "Notes" }), {
    button: 0,
  })
  const box = await screen.findByPlaceholderText<HTMLTextAreaElement>(/Add a note/)
  const type = (value: string) => fireEvent.change(box, { target: { value } })
  const add = () => fireEvent.click(screen.getByRole("button", { name: "Add note" }))

  type("worth keeping ")
  add()
  await screen.findByText("Saving…")
  answer(Response.json({ error: "disk full" }, { status: 500 }))
  await screen.findByText("disk full")
  expect(box.value).toBe("worth keeping ")

  add()
  await screen.findByText("Saving…")
  answer(Response.json({ annotation: {} }))
  await waitFor(() => expect(box.value).toBe(""))

  // What is typed while a note is on its way is the next note.
  type("first")
  add()
  await screen.findByText("Saving…")
  type("first, and more")
  answer(Response.json({ annotation: {} }))
  await screen.findByText("Add note")
  expect(box.value).toBe("first, and more")
})
