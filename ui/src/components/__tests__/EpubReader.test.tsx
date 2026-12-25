// @vitest-environment jsdom
import { act, render, waitFor } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { EpubReader } from "@/components/EpubReader"

// epub.js lays text out, which jsdom cannot, so this stands in for the
// timing that matters: when it jumps, when fonts land, when it is indexed.
const epub = vi.hoisted(() => ({
  calls: [] as Array<string>,
  relocate: undefined as ((location: unknown) => void) | undefined,
  fontsReady: Promise.resolve() as Promise<unknown>,
  indexing: Promise.resolve() as Promise<unknown>,
}))

vi.mock("epubjs", () => ({
  default: () => ({
    ready: Promise.resolve(),
    locations: { generate: () => epub.indexing, total: 0 },
    destroy: () => undefined,
    renderTo: () => ({
      themes: { default: () => undefined },
      on: (event: string, fn: (location: unknown) => void) => {
        if (event === "relocated") epub.relocate = fn
      },
      display: (target?: string) => {
        epub.calls.push(`display ${target}`)
        return Promise.resolve()
      },
      getContents: () => [
        {
          document: { fonts: { ready: epub.fontsReady } },
          expand: () => epub.calls.push("measure"),
        },
      ],
      reportLocation: () =>
        epub.relocate?.({ start: { cfi: "cfi", percentage: 0.71 } }),
      destroy: () => undefined,
    }),
  }),
}))

beforeEach(() => {
  epub.calls = []
  epub.relocate = undefined
  epub.fontsReady = Promise.resolve()
  epub.indexing = Promise.resolve()
})

describe("EpubReader", () => {
  it("resumes again once the fonts have landed and the chapter is remeasured", async () => {
    let land = (_?: unknown) => {}
    epub.fontsReady = new Promise((resolve) => (land = resolve))
    const onReady = vi.fn()
    render(<EpubReader url="/book" initialCfi="cfi" onReady={onReady} />)

    await waitFor(() => expect(epub.calls).toEqual(["display cfi"]))
    expect(onReady).not.toHaveBeenCalled()

    await act(async () => land())
    await waitFor(() => expect(onReady).toHaveBeenCalled())
    expect(epub.calls).toEqual(["display cfi", "measure", "display cfi"])
  })

  it("does not report 0% before the book is indexed", async () => {
    let index = (_?: unknown) => {}
    epub.indexing = new Promise((resolve) => (index = resolve))
    const onProgress = vi.fn()
    render(<EpubReader url="/book" initialCfi="cfi" onProgress={onProgress} />)

    await waitFor(() => expect(epub.relocate).toBeDefined())
    epub.relocate?.({ start: { cfi: "cfi", percentage: 0 } })
    expect(onProgress).toHaveBeenLastCalledWith({ cfi: "cfi", percent: null })

    await act(async () => index())
    await waitFor(() =>
      expect(onProgress).toHaveBeenLastCalledWith({ cfi: "cfi", percent: 0.71 })
    )
  })
})
