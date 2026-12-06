import { polledCounts } from "./usePolledCounts.js";

// Admins see a marker on Administration while backups need attention: the last one failed or
// wasn't copied, or there has been no good one for two days. level is "error", "warning" or 0.
export const useBackupWarning = polledCounts(
  "/admin/api/backups/warning",
  "admin:access",
  ["level", "message"],
);
