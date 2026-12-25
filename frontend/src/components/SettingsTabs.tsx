import type { ReactNode } from "react";
import { useEffect, useId, useRef, useState } from "react";

type SettingsSection = {
  id: string;
  label: string;
  content: ReactNode | ((active: boolean) => ReactNode);
  activeOnly?: boolean;
};

function SettingsTabs({ sections }: { sections: SettingsSection[] }) {
  const [activeHash, setActiveHash] = useState(() => window.location.hash);
  const activeIndex = Math.max(
    0,
    sections.findIndex((section) => `#${section.id}` === activeHash),
  );
  const id = useId();
  const listRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const syncHash = () => setActiveHash(window.location.hash);
    window.addEventListener("popstate", syncHash);
    window.addEventListener("hashchange", syncHash);
    return () => {
      window.removeEventListener("popstate", syncHash);
      window.removeEventListener("hashchange", syncHash);
    };
  }, []);

  useEffect(() => {
    const list = listRef.current;
    if (!list || Object.hasOwn(HTMLElement.prototype, "focusGroup")) {
      return;
    }

    let cancelled = false;
    void import("@microsoft/focusgroup-polyfill/shadowless").then(
      ({ polyfill }) => {
        if (!cancelled) {
          polyfill(list);
        }
      },
    );
    return () => {
      cancelled = true;
    };
  }, []);

  const selectSection = (index: number, button: HTMLButtonElement) => {
    const hash = `#${sections[index].id}`;
    if (window.location.hash !== hash) {
      window.history.pushState(window.history.state, "", hash);
    }
    setActiveHash(hash);
    const scrollOptions = {
      block: "nearest",
      inline: "nearest",
      container: "nearest",
    } as const;
    button.scrollIntoView?.(scrollOptions);
  };

  return (
    <div className="settings-tabs">
      <div
        aria-label="Settings sections"
        className="settings-tabs__list"
        {...{ focusgroup: "tablist inline wrap nomemory" }}
        ref={listRef}
        role="tablist"
      >
        {sections.map((section, index) => (
          <button
            aria-selected={index === activeIndex}
            aria-controls={`${id}-panel-${section.id}`}
            className="settings-tabs__tab"
            {...(index === activeIndex ? { focusgroupstart: "" } : {})}
            id={`${id}-tab-${section.id}`}
            key={section.id}
            onClick={(event) => selectSection(index, event.currentTarget)}
            onFocus={(event) => selectSection(index, event.currentTarget)}
            role="tab"
            type="button"
          >
            {section.label}
          </button>
        ))}
      </div>
      <div className="settings-tabs__panels">
        {sections.map((section, index) => (
          <div
            id={`${id}-panel-${section.id}`}
            aria-labelledby={`${id}-tab-${section.id}`}
            hidden={index !== activeIndex}
            key={section.id}
            ref={(panel) => {
              if (!panel) return;
              // Enhance find-in-page without unmounting unsaved form state.
              panel.hidden = index === activeIndex ? false : "until-found";
              const reveal = () => {
                const button =
                  listRef.current?.querySelectorAll("button")[index];
                if (button) selectSection(index, button);
              };
              panel.addEventListener("beforematch", reveal);
              return () => panel.removeEventListener("beforematch", reveal);
            }}
            role="tabpanel"
          >
            {(!section.activeOnly || index === activeIndex) &&
              (typeof section.content === "function"
                ? section.content(index === activeIndex)
                : section.content)}
          </div>
        ))}
      </div>
    </div>
  );
}

export default SettingsTabs;
