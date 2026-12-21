import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { HttpProxyPanel } from "../components/SettingsPanels";
import {
  buildConfigPayload,
  createFormState,
  defaultFormState,
  getConfigSignature,
} from "../utils";

const interfaces = [
  { index: 0, name: "" },
  { index: 1, name: "eth0" },
];

const baseProps = {
  form: defaultFormState,
  httpProxyText: "0.0.0.0:17891",
  interfaceOptions: interfaces,
  isLoading: false,
  setField: vi.fn(),
};

describe("HttpProxyPanel", () => {
  it("keeps DoH and plain DNS settings separate when switching modes", async () => {
    const setField = vi.fn();
    const form = {
      ...defaultFormState,
      httpProxyDNS: "192.0.2.1",
      httpProxyDoH: "https://dns.example/dns-query",
      httpProxyDoHBootstrap: "192.0.2.2, 192.0.2.3",
    };
    const { rerender } = render(
      <HttpProxyPanel {...baseProps} form={form} setField={setField} />,
    );
    await userEvent.click(screen.getByLabelText("Use DNS over HTTPS (DoH)"));
    expect(setField).toHaveBeenCalledWith("httpProxyDoHEnabled", true);
    const active = { ...form, httpProxyDoHEnabled: true };
    const payload = buildConfigPayload(active, "");
    expect(payload.httpProxyDoHBootstrap).toEqual(["192.0.2.2", "192.0.2.3"]);
    expect(getConfigSignature(payload)).not.toBe(
      getConfigSignature(buildConfigPayload(form, "")),
    );
    const restored = createFormState(payload);
    expect(restored).toEqual(active);
    rerender(<HttpProxyPanel {...baseProps} form={restored} />);
    expect(screen.getByLabelText("DoH URL")).toBeRequired();
    expect(screen.getByLabelText(/Bootstrap IPv4/)).toBeRequired();
    expect(
      screen.queryByLabelText("Interface DNS servers (optional)"),
    ).toBeNull();
  });
  it("edits the dedicated interface DNS servers", async () => {
    const setField = vi.fn();
    render(<HttpProxyPanel {...baseProps} setField={setField} />);
    await userEvent.type(
      screen.getByLabelText("Interface DNS servers (optional)"),
      "1",
    );
    expect(setField).toHaveBeenCalledWith("httpProxyDNS", "1");
  });
  it("renders the HTTP proxy status text", () => {
    render(<HttpProxyPanel {...baseProps} />);
    expect(screen.getByText("0.0.0.0:17891")).toBeInTheDocument();
    expect(screen.queryByText("0.0.0.0:17890")).not.toBeInTheDocument();
  });

  it("renders interface options", () => {
    render(<HttpProxyPanel {...baseProps} />);
    expect(screen.getByRole("option", { name: "None" })).toBeInTheDocument();
    expect(screen.getByRole("option", { name: "eth0" })).toBeInTheDocument();
  });

  it("reflects current httpProxyIface value", () => {
    render(
      <HttpProxyPanel
        {...baseProps}
        form={{ ...defaultFormState, httpProxyIface: "eth0" }}
      />,
    );
    expect(screen.getByRole("combobox")).toHaveValue("eth0");
  });

  it("calls setField('httpProxyIface', ...) when interface changes", async () => {
    const setField = vi.fn();
    render(<HttpProxyPanel {...baseProps} setField={setField} />);
    await userEvent.selectOptions(screen.getByRole("combobox"), "eth0");
    expect(setField).toHaveBeenCalledWith("httpProxyIface", "eth0");
  });

  it("disables interface select while isLoading", () => {
    render(<HttpProxyPanel {...baseProps} isLoading />);
    expect(screen.getByRole("combobox")).toBeDisabled();
  });
});
