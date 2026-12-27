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

import { OidcPanel } from "@/components/settings/OidcPanel"

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

// With the only provider off, or its client ID gone, the switches that then
// had to go off as well were locked on, and the server refused every save.
it("lets every switch be turned off", async () => {
  const saved: Array<Record<string, { enabled: boolean }>> = []
  const stored = {
    forceOnly: true,
    autoProvision: {
      enableAutoProvisioning: false,
      allowLocalAccountLinking: false,
      defaultRole: "user",
      requireAdminApproval: true,
    },
    google: { enabled: true, clientId: "g", clientSecretSet: true },
    github: { enabled: false, clientId: "", clientSecretSet: false },
    generic: {
      enabled: true,
      providerName: "Home",
      clientId: "c",
      clientSecretSet: false,
      issuerUri: "https://id.example.com",
      scopes: "openid",
      claimMapping: { username: "u", email: "e", name: "n" },
    },
    redirectUri: "",
  }
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal("fetch", (_: string, init?: RequestInit) => {
    if (init?.method === "PUT") saved.push(JSON.parse(String(init.body)))
    return Promise.resolve(Response.json(stored))
  })
  render(
    <QueryClientProvider
      client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}
    >
      <OidcPanel />
    </QueryClientProvider>
  )
  const on = (name: string) =>
    screen.getByRole<HTMLButtonElement>("switch", { name })
  await waitFor(() => expect(on("Force OIDC").getAttribute("aria-checked")).toBe("true"))

  const [googleId, , genericId] = screen.getAllByLabelText("Client ID")
  fireEvent.change(googleId!, { target: { value: "" } })
  fireEvent.change(genericId!, { target: { value: "" } })
  for (const name of ["Enable Google", "Enable custom OIDC provider", "Force OIDC"])
    fireEvent.click(on(name))
  fireEvent.click(screen.getByRole("button", { name: "Save all" }))

  await waitFor(() => expect(saved).toHaveLength(1))
  expect(saved[0]).toMatchObject({
    forceOnly: false,
    google: { enabled: false },
    generic: { enabled: false },
  })
  // On is still for a provider that could sign somebody in.
  expect(on("Enable GitHub").disabled).toBe(true)
})
