// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react"
import { afterEach, expect, it, vi } from "vitest"

import { RuleEditor } from "@/components/RuleEditor"

afterEach(cleanup)

// The format select showed EPUB while the rule held nothing, so the form
// looked finished and could not be saved.
it("saves the format it shows", async () => {
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} })
  Element.prototype.scrollIntoView = () => {}
  const onSubmit = vi.fn()
  render(<RuleEditor title="New" initialName="EPUBs" submitLabel="Save" onSubmit={onSubmit} onCancel={() => {}} />)

  fireEvent.keyDown(screen.getAllByRole("combobox").find((c) => c.textContent === "Author")!, { key: "Enter" })
  fireEvent.keyDown(await screen.findByRole("option", { name: "Format" }), { key: "Enter" })
  expect(screen.getAllByRole("combobox").some((c) => c.textContent === "EPUB")).toBe(true)
  fireEvent.click(screen.getByRole("button", { name: "Save" }))

  expect(JSON.stringify(onSubmit.mock.calls)).toContain('"field":"format","op":"eq","value":"EPUB"')
})
