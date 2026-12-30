// The capability arrives once in the fragment. Keep it out of URLs, saved
// drafts and all requests except this server's API calls.
let token = "";
if (location.hash.length > 1 && location.hash !== "#main") {
  token = location.hash.slice(1);
  history.replaceState(null, "", location.pathname + location.search);
}
try {
  if (token) sessionStorage.setItem("ax-dashboard", token);
  else token = sessionStorage.getItem("ax-dashboard") || "";
} catch { /* The launch URL also works without browser storage. */ }

export async function failure(response) {
  if (response.status === 403 || response.status === 401) return "Access expired. Open the full URL printed by ax dash web.";
  const body = await response.json().catch(() => ({}));
  return body.status || "Request failed (" + response.status + "). Select Refresh to retry.";
}

export async function post(path, payload, signal) {
  const response = await fetch("/api/" + path, {
    method: "POST", headers: {"Content-Type": "application/json", "X-Ax-CSRF": token},
    body: JSON.stringify(payload), signal,
  });
  if (response.ok) return response.json();
  let message = await failure(response);
  if (response.status === 409 && path === "layout") {
    message += " Your draft is still open. Cancel and reopen Edit layout to load the latest layout.";
  }
  throw new Error(message);
}

export function readView(query, etag, force, signal) {
  const headers = {"X-Ax-CSRF": token};
  if (etag) {
    headers["If-None-Match"] = etag;
    if (!force) headers.Prefer = "wait=20";
  }
  // Sorting is immediate and local. Different orders share one server view.
  const request = new URLSearchParams(query);
  request.delete("sort");
  request.delete("reverse");
  return fetch("/api/view?" + request, {headers, signal, cache: "no-store"});
}
