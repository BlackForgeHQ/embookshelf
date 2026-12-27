import { describe, expect, it } from "vitest"

import type { Library, Shelf } from "@/api/books"
import { libraryView } from "@/lib/libraryView"
import { parseLibrarySearch, paths } from "@/lib/routes"

const shelf = (over: Partial<Shelf>): Shelf => ({
  id: "s", name: "Picks", slug: "picks", accent: "teal", icon: "star",
  bookCount: 3, isSmart: false, isPublic: false, createdAt: "", ...over,
})
const shelves = {
  shelves: [shelf({}), shelf({ slug: "long", name: "Long ones", isSmart: true })],
  unshelvedCount: 7,
}
const libraries = [{ id: "l", name: "Attic", slug: "attic", bookCount: 12 }] as Array<Library>

/** The view behind a URL, the way the page gets it. */
const at = (url: string) =>
  libraryView(parseLibrarySearch(new URL(url, "http://x").searchParams), shelves, libraries)

describe("libraryView", () => {
  it.each([
    ["/library", "All Books", {}],
    ["/library?library=attic", "Attic", { library: "attic" }],
    ["/library?shelf=picks", "Picks", { shelf: "picks" }],
    ["/library?unshelved=1", "Unshelved", { unshelved: true }],
    ["/library?shelf=picks&library=attic", "Picks in Attic", { shelf: "picks", library: "attic" }],
    ["/library?unshelved=1&library=attic", "Unshelved in Attic", { unshelved: true, library: "attic" }],
    ["/library?shelf=picks&format=PDF", "Picks", { shelf: "picks", format: ["PDF"] }],
    // A book on a shelf and on no shelf is nothing, so the shelf wins, in
    // the title as well as in the request.
    ["/library?shelf=picks&unshelved=1", "Picks", { shelf: "picks" }],
  ])("%s asks for what its title says", (url, title, request) => {
    const view = at(url)
    expect(view.title).toBe(title)
    expect(view.request).toEqual({ sort: "title", ...request })
  })

  it("sends the server's word for recently added", () => {
    expect(at("/library?sort=added").request.sort).toBe("recent")
  })

  it("says why the list is empty", () => {
    expect(at("/library?shelf=picks&format=PDF").empty.title).toBe("No PDF books here.")
    expect(at("/library?shelf=long").empty.body).toMatch(/rules/)
    expect(at("/library?unshelved=1").empty.title).toBe("Every book has a home.")
  })

  it("opening a shelf from Unshelved leaves Unshelved behind", () => {
    expect(paths.library({ unshelved: "1", format: "PDF", shelf: "picks" })).toBe(
      "/library?format=PDF&shelf=picks"
    )
  })
})
