import { reactive } from "vue";

// session.signedOut is set when the server answers any of the app's calls with 401: the session
// ended (sign-out elsewhere, an admin's sign-out-everywhere, a password reset, or 03:00).
// <SignedOutNotice /> in App.vue shows it once for every screen, and polls pause while it is set.
export const session = reactive({ signedOut: false });

let originalFetch = null;
// epoch moves on each time the browser is found signed in again. A 401 to a request sent before
// that (a slow save or poll from the dead session) must not reopen the notice.
let epoch = 0;

function isOwnServer(url) {
  try {
    return new URL(url, window.location.href).origin === window.location.origin;
  } catch {
    return false;
  }
}

// installSessionWatch wraps window.fetch once, so every call the app makes (directly, through
// csrfFetch, or from a composable) reports a 401 without each screen checking for it.
export function installSessionWatch() {
  if (originalFetch) return;
  originalFetch = window.fetch.bind(window);
  window.fetch = async (input, init) => {
    const sentIn = epoch;
    const response = await originalFetch(input, init);
    if (response.status === 401 && sentIn === epoch && isOwnServer(response.url || String(input))) {
      session.signedOut = true;
    }
    return response;
  };
}

// checkSignedIn asks the server whether this browser is signed in again (after signing in in
// another tab) and returns who is signed in, `{ user: { id, username, role }, permissions }`, or
// null while still signed out.
export async function checkSignedIn() {
  const doFetch = originalFetch || window.fetch.bind(window);
  const response = await doFetch("/api/me", {
    headers: { Accept: "application/json" },
    credentials: "same-origin",
    cache: "no-store",
  });
  if (response.status === 401) return null;
  if (!response.ok) throw new Error("The server didn't answer. Try again in a moment.");
  const me = await response.json();
  epoch += 1;
  session.signedOut = false;
  return me;
}
