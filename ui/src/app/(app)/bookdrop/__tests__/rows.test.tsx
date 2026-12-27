// @vitest-environment jsdom
import type { ReactNode } from "react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import type { BookDropItem } from "@/api/bookdrop"
import { uploadBookDrop } from "@/api/bookdrop"
import BookDrop from "../page"

// What is said of one row of the queue stays with that row.

const navigate = vi.fn()
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: navigate, replace: navigate }),
}))
vi.mock("sonner", () => ({ toast: { error: vi.fn(), success: vi.fn() } }))
vi.mock("@/components/TopBar", () => ({
  TopBar: ({ right }: { right?: ReactNode }) => <div>{right}</div>,
}))
// A page that takes as long to draw as the test says.
const draw = vi.hoisted(() => ({ done: [] as Array<(b: Blob | null) => void> }))
vi.mock("@/lib/pdfCover", () => ({
  renderPdfPageOneJpeg: (_url: string, { signal }: { signal: AbortSignal }) =>
    new Promise<Blob | null>((resolve) => {
      signal.addEventListener("abort", () => resolve(null))
      draw.done.push(resolve)
    }),
}))

const row = (id: string, title: string): BookDropItem => ({
  id,
  filename: `${id}.pdf`,
  path: `/bookdrop/${id}.pdf`,
  fileSize: 1024,
  format: "PDF",
  state: "ready",
  progress: 1,
  title,
  hasCover: false,
  discoveredAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
})

let approved: Array<{ id: string; libraryId?: string }>
let covers: Array<string>

beforeEach(async () => {
  approved = []
  covers = []
  draw.done = []
  Element.prototype.scrollIntoView = () => undefined
  Element.prototype.hasPointerCapture = () => false
  vi.stubGlobal("fetch", (url: string, init?: RequestInit) => {
    const reply = (status: number, body: unknown) =>
      Promise.resolve(new Response(JSON.stringify(body), { status }))
    if (url === "/api/v1/bookdrop")
      return reply(200, { items: [row("a", "Dune"), row("b", "Solaris")] })
    if (url === "/api/v1/libraries")
      return reply(200, {
        libraries: [
          { id: "lib1", name: "Fiction" },
          { id: "lib2", name: "Comics" },
        ],
      })
    const [, id = "", verb] = /bookdrop\/(.+)\/(.+)$/.exec(url) ?? []
    if (verb === "cover") {
      covers.push(id)
      return Promise.resolve(new Response(null, { status: 204 }))
    }
    approved.push({ id, ...JSON.parse(String(init?.body ?? "{}")) })
    return id === "a"
      ? reply(500, { error: "disk full" })
      : reply(200, { book: { id: "new" } })
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  await act(async () => {
    render(
      <QueryClientProvider client={client}>
        <BookDrop />
      </QueryClientProvider>
    )
  })
  await screen.findByRole("button", { name: /Approve 2/ }, { timeout: 10_000 })
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const openRow = (id: string) =>
  fireEvent.click(document.querySelector(`[data-item-id="${id}"]`)!)

const addTo = async (library: string) => {
  fireEvent.keyDown(screen.getByRole("combobox"), { key: "Enter" })
  fireEvent.click(await screen.findByRole("option", { name: library }))
}

const byId = (rows: typeof approved) =>
  [...rows].sort((x, y) => x.id.localeCompare(y.id))

describe("approving", () => {
  it("shows a refusal on the row that was refused", async () => {
    fireEvent.click(screen.getByRole("button", { name: /Approve import/ }))
    await screen.findByText("disk full")

    openRow("b")
    expect(screen.queryByText("disk full")).toBeNull()
    openRow("a")
    expect(screen.getByText("disk full")).toBeTruthy()
  })

  it("sends every file where its own row says", async () => {
    openRow("a")
    await addTo("Comics")
    openRow("b")
    await addTo("Fiction")
    fireEvent.click(screen.getByRole("button", { name: /Approve 2/ }))

    await waitFor(() => expect(approved).toHaveLength(2))
    expect(byId(approved)).toEqual([
      { id: "a", libraryId: "lib2" },
      { id: "b", libraryId: "lib1" },
    ])
    // And the one that was refused says so, wherever the reviewer was.
    openRow("a")
    expect(await screen.findByText("disk full")).toBeTruthy()
  })

  it("sends a file nobody chose for where the last choice went", async () => {
    await addTo("Comics")
    fireEvent.click(screen.getByRole("button", { name: /Approve 2/ }))
    await waitFor(() => expect(approved).toHaveLength(2))
    expect(approved.map((r) => r.libraryId)).toEqual(["lib2", "lib2"])
  })
})

describe("the cover drawn for a PDF", () => {
  // Leaving the row stopped the drawing and it was never started again.
  it("is drawn when a row left too soon is opened again", async () => {
    expect(draw.done).toHaveLength(1)
    openRow("b")
    expect(draw.done).toHaveLength(2)
    openRow("a")
    expect(draw.done).toHaveLength(3)

    await act(async () => draw.done[2]!(new Blob(["jpeg"])))
    expect(covers).toEqual(["a"])
  })
})

describe("uploading", () => {
  it("sends the file under its own name", async () => {
    const sent: Array<string> = []
    vi.stubGlobal(
      "XMLHttpRequest",
      class {
        upload = {}
        status = 201
        response = { results: [] }
        onload = () => {}
        open() {}
        send(form: FormData) {
          for (const f of form.getAll("files")) sent.push((f as File).name)
          this.onload()
        }
      }
    )
    const decomposed = "Стругацкий й.epub".normalize("NFD")
    await uploadBookDrop([
      new File(["x"], "Война и мир.epub"),
      new File(["x"], decomposed),
    ])
    expect(sent).toEqual(["Война и мир.epub", "Стругацкий й.epub".normalize("NFC")])
  })
})
