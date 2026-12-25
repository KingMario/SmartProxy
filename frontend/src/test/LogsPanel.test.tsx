import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import LogsPanel from "../components/LogsPanel";

const baseProps = {
  isClearingLogs: false,
  onClearLogs: vi.fn(),
  visibleLogs: [],
};

describe("LogsPanel", () => {
  it("lets keyboard users pause log updates and resume at the latest sample", async () => {
    const { rerender } = render(
      <LogsPanel {...baseProps} visibleLogs={["first"]} />,
    );
    const log = screen.getByRole("log", { name: "Real-time Logs" });
    expect(log).toHaveAttribute("tabindex", "0");
    await userEvent.click(screen.getByRole("button", { name: "Pause logs" }));
    rerender(<LogsPanel {...baseProps} visibleLogs={["second"]} />);
    expect(log).toHaveTextContent("first");
    await userEvent.click(screen.getByRole("button", { name: "Resume logs" }));
    expect(log).toHaveTextContent("second");
  });
  it("renders each log line", () => {
    render(<LogsPanel {...baseProps} visibleLogs={["line 1", "line 2"]} />);
    expect(screen.getByText("line 1")).toBeInTheDocument();
    expect(screen.getByText("line 2")).toBeInTheDocument();
  });

  it("renders nothing in the log console when logs are empty", () => {
    const { container } = render(<LogsPanel {...baseProps} visibleLogs={[]} />);
    expect(container.querySelector(".log-console")?.children).toHaveLength(0);
  });

  it("follows new logs near the bottom, pauses when scrolled up, and resumes at the bottom", () => {
    const { rerender } = render(
      <LogsPanel {...baseProps} visibleLogs={["line 1"]} />,
    );
    const log = screen.getByRole("log");
    let height = 300;
    Object.defineProperties(log, {
      scrollHeight: { get: () => height },
      clientHeight: { value: 100 },
    });

    log.scrollTop = 176;
    fireEvent.scroll(log);
    height = 400;
    rerender(<LogsPanel {...baseProps} visibleLogs={["line 1", "line 2"]} />);
    expect(log.scrollTop).toBe(400);

    log.scrollTop = 50;
    fireEvent.scroll(log);
    height = 500;
    rerender(<LogsPanel {...baseProps} visibleLogs={["line 2", "line 3"]} />);
    expect(log.scrollTop).toBe(50);

    log.scrollTop = 400;
    fireEvent.scroll(log);
    height = 600;
    rerender(<LogsPanel {...baseProps} visibleLogs={["line 3", "line 4"]} />);
    expect(log.scrollTop).toBe(600);
  });

  it("calls onClearLogs when Clear is clicked", async () => {
    const onClearLogs = vi.fn();
    render(<LogsPanel {...baseProps} onClearLogs={onClearLogs} />);
    await userEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(onClearLogs).toHaveBeenCalled();
  });

  it("disables Clear button while isClearingLogs", () => {
    render(<LogsPanel {...baseProps} isClearingLogs />);
    expect(screen.getByRole("button", { name: "Clearing..." })).toBeDisabled();
  });
});
