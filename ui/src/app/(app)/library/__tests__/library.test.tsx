// @vitest-environment jsdom
import type { ReactNode } from "react"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { cleanup, fireEvent, render, screen } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import LibraryPage from "../page"

const navigate = vi.fn()
let query = ""
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: navigate, replace: navigate }),
  useSearchParams: () => new URLSearchParams(query),
}))
// TopBar reads the sidebar context, which this test does not stand up.
vi.mock("@/components/TopBar", () => ({
  TopBar: ({ title }: { title?: ReactNode }) => <h1>{title}</h1>,
}))

const requested: Array<URL> = []

beforeEach(() => {
  requested.length = 0
  navigate.mockReset()
  vi.stubGlobal("fetch", (input: string) => {
    const url = new URL(input, "http://x")
    let body: unknown = { shelves: [], unshelvedCount: 0, libraries: [] }
    if (url.pathname === "/api/v1/books") {
      requested.push(url)
      // Two of the three books stand for the first window.
      const n = Number(url.searchParams.get("limit")) > 500 ? 3 : 2
      body = {
        books: Array.from({ length: n }, (_, i) => ({
          id: String(i), title: `Book ${i}`, author: "A", format: "EPUB", progress: 0, rating: 0,
        })),
        total: 3,
      }
    }
    return Promise.resolve({
      ok: true, status: 200, statusText: "200",
      headers: new Headers({ "content-type": "application/json" }),
      json: () => Promise.resolve(body),
      text: () => Promise.resolve(JSON.stringify(body)),
    })
  })
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const open = (search: string) => {
  query = search
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <LibraryPage />
    </QueryClientProvider>
  )
}

describe("the library page", () => {
  it("counts every match and can show the rest", async () => {
    open("")
    expect(await screen.findByText("2 of 3 volumes")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Show more" }))
    expect(await screen.findByText("3 volumes")).toBeTruthy()
    expect(screen.queryByRole("button", { name: "Show more" })).toBeNull()
    expect(requested.map((u) => u.searchParams.get("limit"))).toEqual(["500", "1000"])
  })

  it("narrows a shelf by format, and keeps both in the URL", async () => {
    open("shelf=picks")
    fireEvent.click(await screen.findByRole("button", { name: "FB2" }))
    expect(navigate.mock.calls[0]?.[0]).toBe("/library?shelf=picks&format=FB2")
    cleanup()
    open("shelf=picks&format=FB2")
    await screen.findByText("2 of 3 volumes")
    const last = requested.at(-1)
    expect(last?.searchParams.get("shelf")).toBe("picks")
    expect(last?.searchParams.get("format")).toBe("FB2")
  })
})
