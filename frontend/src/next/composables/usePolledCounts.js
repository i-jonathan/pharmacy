import { reactive, watch } from "vue";
import { usePermissions } from "./usePermissions.js";
import { session } from "../lib/session.js";

// polledCounts makes a composable for counts polled from `url` (every minute) for users with
// `permission`, such as the sidebar badges. One timer serves every component that asks for them.
export function polledCounts(url, permission, fields) {
  const counts = reactive(Object.fromEntries(fields.map((f) => [f, 0])));
  let timer = null;
  let users = 0;

  async function refresh() {
    // Signed out: don't keep asking every minute; the next tick after signing in resumes.
    if (session.signedOut) return;
    try {
      const r = await fetch(url);
      if (!r.ok) return;
      const data = await r.json();
      for (const f of fields) counts[f] = data[f] || 0;
    } catch {
      // The badge is a convenience; keep the last numbers when the request fails.
    }
  }

  return function use() {
    const { hasPermission } = usePermissions();
    const allowed = () => hasPermission(permission);

    // Only a consumer that started polling may release it; otherwise a component that never
    // started (no permission) would lower the count for the ones that did.
    let started = false;

    // Each tick re-checks the permission: Continue on the signed-out notice can take it away
    // without a reload, and a refused poll would only keep the old count.
    const tick = () => {
      if (allowed()) refresh();
    };

    // wanted: the consumer asked for polling (start), whether or not the permission allows it now.
    let wanted = false;

    function begin() {
      if (!allowed() || started) return;
      started = true;
      users += 1;
      if (!timer) {
        refresh();
        timer = setInterval(tick, 60000);
      }
    }

    function end() {
      if (!started) return;
      started = false;
      users -= 1;
      if (users === 0 && timer) {
        clearInterval(timer);
        timer = null;
      }
    }

    function start() {
      wanted = true;
      begin();
    }

    function stop() {
      wanted = false;
      end();
    }

    // Continue on the signed-out notice can give or take the permission without a reload: start
    // polling for one just given, and stop (and clear the badge) for one taken away.
    watch(allowed, (ok) => {
      if (!wanted) return;
      if (ok) {
        begin();
        return;
      }
      end();
      for (const f of fields) counts[f] = 0;
    });

    // Call after anything that changes the counts, so badges don't linger until the next poll.
    function refreshNow() {
      if (allowed()) refresh();
    }

    return { counts, refresh: refreshNow, start, stop };
  };
}
