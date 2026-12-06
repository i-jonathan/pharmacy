<template>
  <div class="space-y-6">
    <div class="flex items-center justify-between gap-4">
      <div>
        <h2 class="text-xl font-bold">Backups</h2>
        <p class="text-sm text-muted-foreground">
          The server backs up the database once a day, and keeps {{ status?.keep_days ?? 14 }} days.
        </p>
      </div>
      <Button :disabled="running || loading || status?.running" @click="backUpNow">
        <Loader2 v-if="running || status?.running" :size="16" class="mr-2 animate-spin" />
        <DatabaseBackup v-else :size="16" class="mr-2" />
        {{ running || status?.running ? "Backing up…" : "Back up now" }}
      </Button>
    </div>

    <div v-if="loading" class="py-12 text-center text-sm text-muted-foreground">Loading…</div>

    <div v-else-if="loadError" class="py-12 text-center text-sm text-destructive">
      <p class="mb-4">{{ loadError }}</p>
      <Button variant="outline" @click="load">Retry</Button>
    </div>

    <template v-else-if="status">
      <div
        v-if="runError"
        role="alert"
        class="rounded-lg border border-red-300 bg-red-50 p-4 text-sm text-red-800 dark:border-red-900 dark:bg-red-950/40 dark:text-red-200"
      >
        {{ runError }}
      </div>

      <div
        v-if="status.warning.level"
        role="alert"
        :class="[
          'flex gap-3 rounded-lg border p-4 text-sm',
          status.warning.level === 'error'
            ? 'border-red-300 bg-red-50 text-red-800 dark:border-red-900 dark:bg-red-950/40 dark:text-red-200'
            : 'border-amber-300 bg-amber-50 text-amber-900 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-200',
        ]"
      >
        <AlertTriangle :size="18" class="mt-0.5 shrink-0" />
        <p>{{ status.warning.message }}</p>
      </div>

      <div class="grid gap-4 sm:grid-cols-2">
        <div class="rounded-lg border bg-card p-4">
          <p class="text-xs font-medium uppercase tracking-wider text-muted-foreground">Last good backup</p>
          <template v-if="status.last_ok">
            <p class="mt-1 text-lg font-semibold">{{ ago(status.last_ok.started_at) }}</p>
            <p class="text-sm text-muted-foreground">
              {{ when(status.last_ok.started_at) }} · {{ size(status.last_ok.size_bytes) }}
            </p>
          </template>
          <p v-else class="mt-1 text-lg font-semibold">None yet</p>
        </div>
        <div class="rounded-lg border bg-card p-4">
          <p class="text-xs font-medium uppercase tracking-wider text-muted-foreground">Copy</p>
          <p class="mt-1 text-lg font-semibold">{{ copySummary }}</p>
          <p class="text-sm text-muted-foreground">
            {{ status.encrypted ? "Encrypted with the backup password" : "No copy is made" }}
          </p>
        </div>
      </div>

      <dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 rounded-lg border bg-card p-4 text-sm">
        <dt class="text-muted-foreground">Backup folder</dt>
        <dd class="break-all font-mono text-xs leading-5">{{ status.dir }}</dd>
        <dt class="text-muted-foreground">Copy folder</dt>
        <dd class="break-all font-mono text-xs leading-5">{{ status.copy_dir || "Not set" }}</dd>
        <dt class="text-muted-foreground">PostgreSQL tools</dt>
        <dd :class="status.tools_found ? '' : 'text-destructive'">
          {{ status.tools_found ? status.tool_version : status.tool_error }}
        </dd>
      </dl>

      <div>
        <h3 class="mb-2 text-sm font-semibold">Recent backups</h3>
        <p v-if="status.runs.length === 0" class="text-sm text-muted-foreground">No backups yet.</p>
        <ul v-else class="divide-y rounded-lg border bg-card">
          <li v-for="run in status.runs" :key="run.id" class="flex items-start gap-3 p-3 text-sm">
            <CheckCircle2 v-if="run.status === 'ok'" :size="18" class="mt-0.5 shrink-0 text-green-700 dark:text-green-500" />
            <XCircle v-else-if="run.status === 'failed'" :size="18" class="mt-0.5 shrink-0 text-destructive" />
            <Loader2 v-else :size="18" class="mt-0.5 shrink-0 animate-spin text-muted-foreground" />
            <div class="min-w-0 flex-1">
              <p class="font-medium">
                {{ when(run.started_at) }}
                <span class="font-normal text-muted-foreground">
                  · {{ run.trigger === "manual" ? `by ${run.requested_by || "an admin"}` : "daily" }}
                  <template v-if="run.size_bytes"> · {{ size(run.size_bytes) }}</template>
                </span>
              </p>
              <p v-if="run.error" class="break-words text-destructive">{{ run.error }}</p>
              <p v-else-if="run.status === 'ok'" :class="copyClass(run)">{{ copyText(run) }}</p>
            </div>
          </li>
        </ul>
      </div>

      <div class="rounded-lg border bg-muted/40 p-4 text-sm text-muted-foreground">
        <p class="mb-1 font-medium text-foreground">Keep the copy safe</p>
        <p>
          A backup holds every customer's name, phone number and health readings. The copy is
          encrypted, but keep the drive somewhere safe, and keep the backup password written down
          away from this computer: without it the copy can't be restored. How to restore is in
          docs/backups.md.
        </p>
      </div>
    </template>
  </div>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref } from "vue";
import { AlertTriangle, CheckCircle2, DatabaseBackup, Loader2, XCircle } from "lucide-vue-next";
import { Button } from "@/components/ui/button";
import { csrfFetch } from "../../lib/csrf.js";
import { readError } from "../../lib/api.js";
import { useBackupWarning } from "../../composables/useBackupWarning.js";

const status = ref(null);
const loading = ref(true);
const loadError = ref("");
const running = ref(false);
const runError = ref("");
const { refresh: refreshWarning } = useBackupWarning();

async function load() {
  loadError.value = "";
  try {
    const res = await fetch("/admin/api/backups");
    if (!res.ok) {
      loadError.value = (await readError(res, "Couldn't load the backups.")).message;
      return;
    }
    status.value = await res.json();
  } catch {
    loadError.value = "Couldn't reach the server.";
  } finally {
    loading.value = false;
  }
}

// The server answers Back up now at once and makes the backup in the background; the panel
// reloads every couple of seconds until it is done.
let polling = false;
let unmounted = false;
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function followRun() {
  if (polling) return;
  polling = true;
  try {
    while (!unmounted && status.value?.running) {
      await sleep(2000);
      if (!unmounted) await load();
    }
  } finally {
    polling = false;
    refreshWarning();
  }
}

async function backUpNow() {
  running.value = true;
  runError.value = "";
  try {
    const res = await csrfFetch("/admin/api/backups", { method: "POST" });
    if (!res.ok) {
      runError.value = (await readError(res, "The backup couldn't be started.")).message;
    }
    // Keep the button busy until the reloaded status says the backup is running, so a second
    // click can't land in between and be refused.
    await load();
  } catch {
    runError.value = "Couldn't reach the server.";
  } finally {
    running.value = false;
  }
  followRun();
}

function copyText(run) {
  const text = copyTexts[run.copy_status] || "";
  if (run.copy_status === "copied" && run.copy_error) return `Copied, but ${run.copy_error}`;
  return run.copy_error ? `${text}: ${run.copy_error}` : text;
}

const copyTexts = {
  copied: "Copied",
  no_copy_dir: "Not copied: no copy folder is set",
  no_password: "Not copied: no backup password is set",
  copy_failed: "Not copied",
};

function copyClass(run) {
  if (run.copy_status === "copied" && run.copy_error) return "break-words text-amber-700 dark:text-amber-400";
  if (run.copy_status === "copied") return "text-muted-foreground";
  if (run.copy_status === "copy_failed") return "break-words text-destructive";
  return "text-amber-700 dark:text-amber-400";
}

const copySummary = computed(() => {
  const s = status.value;
  if (!s.copy_dir) return "Not set";
  if (!s.last_ok) return "Nothing copied yet";
  if (s.last_ok.copy_status === "no_password") return "Not copied: no password set";
  // The folder was set after the last backup: the next one copies (and catches up).
  if (s.last_ok.copy_status === "no_copy_dir") return "Not copied yet";
  if (s.last_ok.copy_status !== "copied") return "Behind";
  return s.last_ok.copy_error ? "Partly copied" : "Up to date";
});

const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });
function when(iso) {
  return dateFormat.format(new Date(iso));
}

function ago(iso) {
  const minutes = Math.round((Date.now() - new Date(iso).getTime()) / 60000);
  if (minutes < 1) return "Just now";
  if (minutes < 60) return `${minutes} minute${minutes === 1 ? "" : "s"} ago`;
  const hours = Math.round(minutes / 60);
  if (hours < 48) return `${hours} hour${hours === 1 ? "" : "s"} ago`;
  return `${Math.round(hours / 24)} days ago`;
}

function size(bytes) {
  if (!bytes) return "";
  if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

onMounted(async () => {
  await load();
  followRun(); // a backup may already be running (the daily one, or another admin's)
});
onUnmounted(() => {
  unmounted = true;
});
</script>
