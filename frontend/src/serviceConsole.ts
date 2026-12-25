let session = "";
const storageKey = "smartproxy.console";

export async function initializeConsole() {
  if (!location.hash.startsWith("#ticket=")) {
    try {
      session = sessionStorage.getItem(storageKey) ?? "";
    } catch {
      session = "";
    }
    return;
  }
  const ticket = location.hash.slice(8);
  history.replaceState(null, "", location.pathname);
  const res = await fetch("/service/session", {
    method: "POST",
    headers: { "X-SmartProxy-Ticket": ticket },
    redirect: "error",
  });
  if (!res.ok) throw new Error("Invalid console ticket");
  session = await res.text();
  try {
    sessionStorage.setItem(storageKey, session);
  } catch {
    /* Session remains in memory. */
  }
}

export function consoleHeaders(input: RequestInfo | URL, init?: HeadersInit) {
  const headers = new Headers(init);
  if (session) {
    const url = new URL(
      input instanceof Request ? input.url : String(input),
      location.origin,
    );
    if (url.origin === location.origin && url.pathname.startsWith("/api/"))
      headers.set("Authorization", "Bearer " + session);
  }
  return headers;
}
