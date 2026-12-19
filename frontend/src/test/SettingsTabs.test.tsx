import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import SettingsTabs from "../components/SettingsTabs";

const sections = [
  { id: "general", label: "General", content: "General settings" },
  { id: "network", label: "Network & DNS", content: "Network settings" },
];

describe("SettingsTabs URL fragments", () => {
  it.each([
    ["#network", "Network & DNS"],
    ["#unknown", "General"],
    ["", "General"],
  ])("opens %s with %s selected", (hash, label) => {
    window.history.replaceState(null, "", `/${hash}`);
    render(<SettingsTabs sections={sections} />);
    expect(screen.getByRole("tabpanel", { name: label })).toBeVisible();
  });

  it("records one history entry per selection and restores tabs on navigation", async () => {
    window.history.replaceState(null, "", "/?view=settings");
    render(<SettingsTabs sections={sections} />);
    const historyLength = window.history.length;

    await userEvent.click(screen.getByRole("tab", { name: "Network & DNS" }));
    expect(window.location.hash).toBe("#network");
    expect(window.location.search).toBe("?view=settings");
    expect(window.history.length).toBe(historyLength + 1);

    const navigateHistory = async (direction: "back" | "forward") => {
      await act(async () => {
        const navigated = new Promise<void>((resolve) => {
          window.addEventListener("popstate", () => resolve(), { once: true });
        });
        window.history[direction]();
        await navigated;
      });
    };

    await navigateHistory("back");
    expect(screen.getByRole("tabpanel", { name: "General" })).toBeVisible();
    await navigateHistory("forward");
    expect(
      screen.getByRole("tabpanel", { name: "Network & DNS" }),
    ).toBeVisible();
  });
});
