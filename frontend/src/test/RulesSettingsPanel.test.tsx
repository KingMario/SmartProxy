import { describe, it, expect, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { RulesSettingsPanel } from "../components/SettingsPanels";
import { defaultFormState } from "../utils";

const baseProps = {
  form: defaultFormState,
  isLoading: false,
  isUpdatingGFWList: false,
  onUpdateGFWList: vi.fn(),
  setField: vi.fn(),
};

describe("RulesSettingsPanel", () => {
  it("calls setField('bypassDomains', ...) when bypass domain is added", async () => {
    const setField = vi.fn();
    render(<RulesSettingsPanel {...baseProps} setField={setField} />);
    await userEvent.type(screen.getByLabelText("Bypass Domains (Direct)"), "direct.com{Enter}");
    expect(setField).toHaveBeenCalledWith("bypassDomains", ["direct.com"]);
  });

  it("calls setField('extraGfwDomains', ...) when extra GFW domain is added", async () => {
    const setField = vi.fn();
    render(<RulesSettingsPanel {...baseProps} setField={setField} />);
    await userEvent.type(screen.getByLabelText("Extra GFW Domains"), "google.com{Enter}");
    expect(setField).toHaveBeenCalledWith("extraGfwDomains", ["google.com"]);
  });

  it("reflects gfwlistUrl value", () => {
    render(
      <RulesSettingsPanel
        {...baseProps}
        form={{
          ...defaultFormState,
          gfwlistUrl: "https://example.com/gfw.txt",
        }}
      />,
    );
    expect(screen.getByRole("textbox", { name: /gfwlist url/i })).toHaveValue(
      "https://example.com/gfw.txt",
    );
  });

  it("calls setField('gfwlistUrl', ...) when GFWList URL changes", async () => {
    const setField = vi.fn();
    render(<RulesSettingsPanel {...baseProps} setField={setField} />);
    const urlInput = screen.getByRole("textbox", { name: /gfwlist url/i });
    await userEvent.click(urlInput);
    await userEvent.keyboard("x");
    expect(setField).toHaveBeenCalledWith("gfwlistUrl", "x");
  });

  it("requests a GFWList update when the update button is clicked", async () => {
    const onUpdateGFWList = vi.fn();
    render(
      <RulesSettingsPanel {...baseProps} onUpdateGFWList={onUpdateGFWList} />,
    );

    await userEvent.click(
      screen.getByRole("button", { name: /check for gfwlist updates/i }),
    );

    expect(onUpdateGFWList).toHaveBeenCalledOnce();
  });

  it("disables all inputs while isLoading", () => {
    render(<RulesSettingsPanel {...baseProps} isLoading />);
    for (const el of screen.getAllByRole("textbox")) {
      expect(el).toBeDisabled();
    }
  });
});
