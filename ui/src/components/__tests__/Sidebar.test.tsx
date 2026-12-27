// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, expect, it, vi } from "vitest"

import { AppSidebar } from "@/components/Sidebar"
import { ShelfDraftProvider } from "@/components/ShelfDraftProvider"
import { SidebarProvider } from "@/components/ui/sidebar"
import { TooltipProvider } from "@/components/ui/tooltip"

const replace = vi.fn()
let query = ""
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: vi.fn(), replace }),
  usePathname: () => "/library",
  useSearchParams: () => new URLSearchParams(query),
}))

afterEach(() => {
  cleanup()
  replace.mockReset()
  vi.unstubAllGlobals()
})

// Sharing a shelf changes its address. The page showing it kept the old one
// and turned into an empty shelf with no name.
it.each([
  ["shelf=picks&layout=list", ["/library?shelf=public%3Apicks&layout=list"]],
  ["shelf=other", []],
])("follows a shelf to its new address from ?%s", async (search, want) => {
  query = search
  let published = false
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal("fetch", (_: string, init?: RequestInit) => {
    const shelf = {
      id: "s", name: "Picks", slug: "picks", accent: "teal", icon: "star",
      bookCount: 1, isSmart: false, isPublic: false, createdAt: "",
    }
    if (init?.method === "PUT") {
      published = true
      return Promise.resolve(Response.json({ shelf: { ...shelf, slug: "public:picks", isPublic: true } }))
    }
    return Promise.resolve(
      Response.json({
        user: { id: "u", role: "admin", status: "active", display: "A", initials: "A", email: "a@b.c" },
        libraries: [], shelves: [shelf], unshelvedCount: 0,
      })
    )
  })
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <TooltipProvider>
        <ShelfDraftProvider>
          <SidebarProvider>
            <AppSidebar />
          </SidebarProvider>
        </ShelfDraftProvider>
      </TooltipProvider>
    </QueryClientProvider>
  )

  fireEvent.click(await screen.findByRole("button", { name: "Share Picks with all users" }))
  await waitFor(() => expect(published).toBe(true))
  await new Promise((r) => setTimeout(r, 20))

  expect(replace.mock.calls.map(([href]) => href)).toEqual(want)
})
