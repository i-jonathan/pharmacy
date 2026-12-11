<template>
  <div v-if="!canImport" class="p-4 sm:p-6 lg:p-8">
    <h1 class="text-2xl font-semibold tracking-tight">Import products</h1>
    <p class="mt-2 text-sm text-muted-foreground">
      Only managers can import products. Ask a manager to load the spreadsheet for you.
    </p>
  </div>
  <div v-else class="space-y-5 p-4 sm:p-6 lg:p-8">
    <header class="flex flex-wrap items-start justify-between gap-3">
      <div>
        <h1 class="text-2xl font-semibold tracking-tight">Import products</h1>
        <p class="mt-1 max-w-2xl text-sm text-muted-foreground">
          Load your product list, prices and opening stock from one spreadsheet. Every row is checked
          first, and nothing is saved until you press Import.
        </p>
      </div>
      <Button variant="outline" as-child>
        <a href="/inventory/import/template.csv" download>
          <Download :size="16" class="mr-2" />
          Download template
        </a>
      </Button>
    </header>

    <p
      v-if="notice"
      class="rounded-md border px-3 py-2 text-sm"
      :class="notice.error ? 'border-destructive/30 bg-destructive/5 text-destructive' : 'border-border bg-muted/40'"
      role="status"
    >
      {{ notice.text }}
      <RouterLink v-if="notice.done" to="/products" class="ml-1 font-medium underline">Go to Products</RouterLink>
    </p>

    <!-- ===== PICK A FILE ===== -->
    <section class="rounded-lg border border-border bg-card p-4">
      <label class="block text-sm font-medium" for="import-file">Spreadsheet (CSV or Excel .xlsx, up to 5 MB)</label>
      <div class="mt-2 flex flex-wrap items-center gap-3">
        <input
          id="import-file"
          ref="fileInput"
          type="file"
          accept=".csv,.xlsx,text/csv,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
          class="text-sm file:mr-3 file:rounded-md file:border file:border-border file:bg-background file:px-3 file:py-1.5 file:text-sm"
          :disabled="checking"
          @change="pickFile"
        />
        <Button v-if="file && !checking" variant="outline" size="sm" @click="chooseAgain">
          <RotateCw :size="14" class="mr-1" />
          Choose the fixed file
        </Button>
        <span v-if="checking" class="flex items-center text-sm text-muted-foreground">
          <RotateCw :size="14" class="mr-2 animate-spin" />
          Checking every row…
        </span>
      </div>
      <p class="mt-2 text-xs text-muted-foreground">
        Use the template's column names. Name, category, cost price and selling price are required.
        Products already in the shop (same barcode or same name) are skipped, never changed.
      </p>
    </section>

    <!-- ===== REPORT ===== -->
    <section v-if="report" class="space-y-4">
      <div class="grid gap-3 sm:grid-cols-3">
        <div class="rounded-lg border border-border bg-card p-3">
          <p class="text-xs uppercase tracking-wider text-muted-foreground">New products</p>
          <p class="text-2xl font-semibold">{{ report.summary.new }}</p>
          <p class="text-xs text-muted-foreground">{{ report.summary.opening_stock }} with opening stock</p>
        </div>
        <div class="rounded-lg border border-border bg-card p-3">
          <p class="text-xs uppercase tracking-wider text-muted-foreground">Already in the shop</p>
          <p class="text-2xl font-semibold">{{ report.summary.skip }}</p>
          <p class="text-xs text-muted-foreground">Skipped</p>
        </div>
        <div
          class="rounded-lg border p-3"
          :class="report.summary.error ? 'border-destructive/40 bg-destructive/5' : 'border-border bg-card'"
        >
          <p class="text-xs uppercase tracking-wider text-muted-foreground">Rows with problems</p>
          <p class="text-2xl font-semibold" :class="{ 'text-destructive': report.summary.error }">{{ report.summary.error }}</p>
          <p class="text-xs text-muted-foreground">{{ report.summary.error ? "Fix these in the file, then choose it again" : "None" }}</p>
        </div>
      </div>

      <p v-if="newCategories.length" class="text-sm">
        <span class="font-medium">New categories:</span> {{ newCategories.join(", ") }}
      </p>
      <p v-if="ignoredColumns.length" class="text-sm text-muted-foreground">
        These columns aren't used and will be ignored: {{ ignoredColumns.join(", ") }}
      </p>

      <div class="flex flex-wrap gap-2">
        <Button v-if="report.summary.error" variant="outline" @click="downloadProblems">
          <Download :size="16" class="mr-2" />
          Download problems
        </Button>
        <Button v-if="canSave" :disabled="checking" @click="startImport">
          <Upload :size="16" class="mr-2" />
          Import {{ report.summary.new }} {{ report.summary.new === 1 ? "product" : "products" }}
        </Button>
      </div>

      <div class="overflow-x-auto rounded-lg border border-border">
        <table class="w-full text-sm">
          <thead class="bg-muted/30 text-xs uppercase tracking-wider text-muted-foreground">
            <tr>
              <th class="w-16 p-2 text-left">Line</th>
              <th class="p-2 text-left">Product</th>
              <th class="p-2 text-left">Category</th>
              <th class="w-32 p-2 text-left">Status</th>
              <th class="p-2 text-left">Details</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in shownRows" :key="row.line" class="border-t border-border align-top">
              <td class="p-2 text-muted-foreground">{{ row.line }}</td>
              <td class="p-2">{{ row.name || "—" }}</td>
              <td class="p-2">
                {{ row.category || "—" }}
                <span v-if="row.new_category" class="ml-1 text-xs text-muted-foreground">(new)</span>
              </td>
              <td class="p-2">
                <span class="rounded px-2 py-0.5 text-xs font-medium" :class="statusClass(row.status)">
                  {{ statusLabel(row.status) }}
                </span>
              </td>
              <td class="p-2">
                <ul v-if="row.problems?.length" class="space-y-0.5 text-destructive">
                  <li v-for="(p, i) in row.problems" :key="i">
                    <span class="font-medium">{{ p.column }}:</span> {{ p.message }}
                  </li>
                </ul>
                <span v-else-if="row.status === 'skip'" class="text-muted-foreground">{{ row.skip_reason }}</span>
                <span v-else class="text-muted-foreground">{{ rowDetails(row) }}</span>
              </td>
            </tr>
          </tbody>
        </table>
        <p v-if="hiddenRows" class="border-t border-border p-2 text-xs text-muted-foreground">
          {{ hiddenRows }} more rows without problems aren't shown.
        </p>
      </div>
    </section>
  </div>
</template>

<script setup>
import { ref, computed } from "vue";
import { RouterLink } from "vue-router";
import { Download, RotateCw, Upload } from "lucide-vue-next";
import { Button } from "@/components/ui/button";
import { csrfFetch } from "../lib/csrf.js";
import { readError, newRetryKey } from "../lib/api.js";
import { usePermissions } from "../composables/usePermissions.js";
import { useConfirm } from "../composables/useConfirm.js";

// Rows without problems shown in the table; problem rows are always all shown.
const MAX_CLEAN_ROWS = 300;

const { permissions } = usePermissions();
const canImport = computed(() => permissions.value["inventory:edit"]);
const { confirm } = useConfirm();

const fileInput = ref(null);
const file = ref(null);
// One retry key per chosen file, so a repeated Import of the same file can't save it twice.
const retryKey = ref("");
const report = ref(null);
const checking = ref(false);
const notice = ref(null);

const newCategories = computed(() => report.value?.new_categories || []);
const ignoredColumns = computed(() => report.value?.ignored_columns || []);
const canSave = computed(() => report.value && !report.value.summary.error && report.value.summary.new > 0);

const order = { error: 0, new: 1, skip: 2 };
const sortedRows = computed(() =>
  [...(report.value?.rows || [])].sort((a, b) => order[a.status] - order[b.status] || a.line - b.line),
);
const shownRows = computed(() => {
  const problems = sortedRows.value.filter((r) => r.status === "error");
  const rest = sortedRows.value.filter((r) => r.status !== "error");
  return problems.concat(rest.slice(0, MAX_CLEAN_ROWS));
});
const hiddenRows = computed(() => sortedRows.value.length - shownRows.value.length);

function statusLabel(status) {
  return { new: "New", skip: "Skipped", error: "Problem" }[status] || status;
}

function statusClass(status) {
  if (status === "error") return "bg-destructive/10 text-destructive";
  if (status === "skip") return "bg-muted text-muted-foreground";
  return "bg-primary/10 text-primary";
}

function rowDetails(row) {
  const parts = [];
  if (row.opening_quantity) parts.push(`${row.opening_quantity} in stock`);
  if (row.price_options) parts.push(`${row.price_options} extra price ${row.price_options === 1 ? "option" : "options"}`);
  return parts.join(", ") || "Ready to import";
}

// A browser won't send a file that changed on disk since it was picked, so after fixing the file
// it has to be picked again. Clearing the box first makes picking the same name count as a change.
// The old pick is dropped first, so cancelling the picker leaves an empty page, not a report
// with an Import button for a file that can no longer be sent.
function chooseAgain() {
  if (!fileInput.value) return;
  fileInput.value.value = "";
  file.value = null;
  report.value = null;
  notice.value = null;
  fileInput.value.click();
}

const CHANGED_FILE = "The file couldn't be sent. If you changed it since choosing it, choose it again; otherwise check the connection.";

function pickFile(event) {
  file.value = event.target.files?.[0] || null;
  retryKey.value = newRetryKey();
  report.value = null;
  notice.value = null;
  if (file.value) check();
}

function formWith(extra = {}) {
  const form = new FormData();
  form.append("file", file.value);
  for (const [k, v] of Object.entries(extra)) form.append(k, v);
  return form;
}

async function check() {
  if (!file.value) return;
  checking.value = true;
  notice.value = null;
  try {
    let res;
    try {
      res = await csrfFetch("/inventory/import/preview", { method: "POST", body: formWith() });
    } catch {
      notice.value = { error: true, text: CHANGED_FILE };
      return;
    }
    if (!res.ok) {
      report.value = null;
      notice.value = { error: true, text: (await readError(res, "The file couldn't be checked.")).message };
      return;
    }
    report.value = await res.json().catch(() => null);
    if (!report.value) notice.value = { error: true, text: "The server's answer couldn't be read. Try again." };
  } finally {
    checking.value = false;
  }
}

async function startImport() {
  const s = report.value.summary;
  const lines = [`${s.new} new ${s.new === 1 ? "product" : "products"}`];
  if (s.opening_stock) lines.push(`Opening stock for ${s.opening_stock}, received as "Opening stock (import)"`);
  if (newCategories.value.length) lines.push(`New categories: ${newCategories.value.join(", ")}`);
  if (s.skip) lines.push(`${s.skip} already in the shop, skipped`);
  let result = null;
  const ok = await confirm({
    title: "Import these products?",
    message: "They can be sold straight away. The import is recorded with your name.",
    lines,
    confirmLabel: `Import ${s.new}`,
    busyLabel: "Importing…",
    cancelLabel: "Go back",
    run: async () => {
      result = await postImport();
    },
  });
  if (!ok || !result) return;
  const skipped = result.skipped ? ` ${result.skipped} already in the shop were skipped.` : "";
  const stock = result.opening_stock ? ` Opening stock is in Received items history.` : "";
  notice.value = {
    done: true,
    text: `Imported ${result.created} ${result.created === 1 ? "product" : "products"}.${skipped}${stock}`,
  };
  report.value = null;
  file.value = null;
  if (fileInput.value) fileInput.value.value = "";
}

// postImport throws a message for the dialog to show; a refusal for row problems also swaps in
// the fresh report, so the table shows what changed since the preview.
async function postImport() {
  let res;
  try {
    res = await csrfFetch("/inventory/import", {
      method: "POST",
      body: formWith({ idempotency_key: retryKey.value }),
    });
  } catch {
    throw new Error(`${CHANGED_FILE} Pressing Import again never saves it twice.`);
  }
  if (res.ok) return res.json();
  const { message, code } = await readError(res.clone(), "The import failed. Nothing was saved.");
  if (code === "import_problems") {
    const body = await res.json().catch(() => ({}));
    if (body.report) report.value = body.report;
    throw new Error("Some rows have problems now, so nothing was saved. Close this and check the table.");
  }
  if (code === "already_saved") {
    throw new Error("This import was already saved, from another file or by someone else. Choose the file again to start over.");
  }
  throw new Error(message);
}

function csvCell(value) {
  const text = String(value ?? "");
  // A leading =, +, - or @ would run as a formula in a spreadsheet.
  const safe = /^[=+\-@]/.test(text) ? `'${text}` : text;
  return /[",\n\r]/.test(safe) ? `"${safe.replace(/"/g, '""')}"` : safe;
}

function downloadProblems() {
  const lines = [["line", "name", "column", "problem"].join(",")];
  for (const row of sortedRows.value) {
    for (const p of row.problems || []) {
      lines.push([row.line, row.name, p.column, p.message].map(csvCell).join(","));
    }
  }
  const blob = new Blob([lines.join("\r\n") + "\r\n"], { type: "text/csv;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = "product-import-problems.csv";
  a.click();
  URL.revokeObjectURL(url);
}
</script>
