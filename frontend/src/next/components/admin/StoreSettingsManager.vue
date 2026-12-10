<template>
  <div class="space-y-6">
    <div>
      <h2 class="text-xl font-bold">Store</h2>
      <p class="text-sm text-muted-foreground">
        Your pharmacy's name shows on every screen, the sign-in page and printed slips. The address,
        phone and footer print on receipts.
      </p>
    </div>

    <div v-if="loading" class="py-12 text-center text-sm text-muted-foreground">Loading…</div>

    <div v-else-if="loadError" class="py-12 text-center text-sm text-destructive">
      <p class="mb-4">{{ loadError }}</p>
      <Button variant="outline" @click="load">Retry</Button>
    </div>

    <div v-else class="grid gap-6 lg:grid-cols-[minmax(0,1fr)_18rem]">
      <form class="space-y-6" novalidate @submit.prevent="save">
        <fieldset class="space-y-4" :disabled="saving">
          <legend class="mb-1 text-sm font-semibold">Store details</legend>
          <div>
            <label for="store-name" class="text-xs font-semibold uppercase tracking-wider text-muted-foreground">Store name</label>
            <input
              id="store-name"
              v-model="form.name"
              maxlength="80"
              required
              autocomplete="organization"
              class="mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm disabled:opacity-70"
            />
          </div>
          <div>
            <label for="store-address" class="text-xs font-semibold uppercase tracking-wider text-muted-foreground">Address</label>
            <textarea
              id="store-address"
              v-model="form.address"
              rows="3"
              maxlength="200"
              aria-describedby="store-address-help"
              class="mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm disabled:opacity-70"
            />
            <p id="store-address-help" class="mt-1 text-xs text-muted-foreground">
              Optional. Up to 3 lines; each prints on its own line.
            </p>
          </div>
          <div>
            <label for="store-phone" class="text-xs font-semibold uppercase tracking-wider text-muted-foreground">Phone</label>
            <input
              id="store-phone"
              v-model="form.phone"
              type="tel"
              inputmode="tel"
              maxlength="40"
              autocomplete="off"
              placeholder="0803 123 4567"
              aria-describedby="store-phone-help"
              class="mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm disabled:opacity-70"
            />
            <p id="store-phone-help" class="mt-1 text-xs text-muted-foreground">
              Optional. Printed as "Tel:" under the address.
            </p>
          </div>
        </fieldset>

        <fieldset class="space-y-4 border-t border-border pt-5" :disabled="saving">
          <legend class="sr-only">Receipt</legend>
          <p aria-hidden="true" class="text-sm font-semibold">Receipt</p>
          <div>
            <label for="store-footer" class="text-xs font-semibold uppercase tracking-wider text-muted-foreground">Receipt footer</label>
            <textarea
              id="store-footer"
              v-model="form.receipt_footer"
              rows="3"
              maxlength="200"
              aria-describedby="store-footer-help"
              class="mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm disabled:opacity-70"
            />
            <p id="store-footer-help" class="mt-1 text-xs text-muted-foreground">
              Optional. Printed at the bottom of receipts, up to 3 lines (for example a thank-you or
              your returns policy).
            </p>
          </div>
        </fieldset>

        <p
          v-if="saveError"
          role="alert"
          class="rounded-lg border border-red-300 bg-red-50 p-3 text-sm text-red-800 dark:border-red-900 dark:bg-red-950/40 dark:text-red-200"
        >
          {{ saveError }}
        </p>
        <p v-else-if="savedNotice" role="status" class="text-sm text-emerald-700 dark:text-emerald-400">
          {{ savedNotice }}
        </p>

        <div class="flex gap-2">
          <Button type="submit" :disabled="saving || !changed || needsReload">
            <Loader2 v-if="saving" :size="16" class="mr-2 animate-spin" />
            {{ saving ? "Saving…" : "Save" }}
          </Button>
          <Button type="button" variant="outline" :disabled="saving || !changed" @click="reset">
            Undo changes
          </Button>
        </div>
      </form>

      <aside aria-label="Receipt preview">
        <p class="mb-2 text-xs font-semibold uppercase tracking-wider text-muted-foreground">Receipt preview</p>
        <div class="rounded-md border border-border bg-white p-4 font-mono text-xs leading-5 text-black shadow-sm">
          <p class="break-words text-center text-sm font-bold">{{ form.name.trim() || "Store name" }}</p>
          <p v-for="(line, i) in lines(form.address)" :key="'a' + i" class="break-words text-center">{{ line }}</p>
          <p v-if="form.phone.trim()" class="break-words text-center">Tel: {{ form.phone.trim() }}</p>
          <hr class="my-2 border-dashed border-black" />
          <p class="text-center text-neutral-500">… items and total …</p>
          <hr class="my-2 border-dashed border-black" />
          <p v-for="(line, i) in lines(form.receipt_footer)" :key="'f' + i" class="break-words text-center">{{ line }}</p>
        </div>
      </aside>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, reactive, ref, watch } from "vue";
import { Loader2 } from "lucide-vue-next";
import { Button } from "@/components/ui/button";
import { csrfFetch } from "../../lib/csrf.js";
import { readError } from "../../lib/api.js";
import { setStoreSettings } from "../../composables/useStoreSettings.js";

const FIELDS = ["name", "address", "phone", "receipt_footer"];
const LABELS = {
  name: "the store name", address: "the address", phone: "the phone", receipt_footer: "the receipt footer",
};

const loading = ref(true);
const loadError = ref("");
const saving = ref(false);
const saveError = ref("");
const savedNotice = ref("");
const loaded = ref(null);
const needsReload = ref(false);
const form = reactive({ name: "", address: "", phone: "", receipt_footer: "" });

const changed = computed(
  () => loaded.value !== null && FIELDS.some((f) => form[f] !== loaded.value[f]),
);

function lines(text) {
  return String(text || "")
    .split("\n")
    .map((line) => line.trim())
    .filter(Boolean);
}

function apply(settings) {
  loaded.value = settings;
  for (const f of FIELDS) form[f] = settings[f] ?? "";
  setStoreSettings(settings);
}

function reset() {
  if (loaded.value) for (const f of FIELDS) form[f] = loaded.value[f] ?? "";
  if (!needsReload.value) saveError.value = "";
  savedNotice.value = "";
}

// "Saved." describes the form only until it is edited again.
watch(changed, (isChanged) => {
  if (isChanged) savedNotice.value = "";
});

async function load() {
  loading.value = true;
  loadError.value = "";
  try {
    const res = await fetch("/admin/api/store-settings", { headers: { Accept: "application/json" } });
    if (!res.ok) {
      loadError.value = (await readError(res, "Could not load the store details.")).message;
      return;
    }
    apply(await res.json());
  } catch {
    loadError.value = "Could not reach the server. Check the connection and try again.";
  } finally {
    loading.value = false;
  }
}

async function save() {
  saveError.value = "";
  savedNotice.value = "";
  if (!form.name.trim()) {
    saveError.value = "Enter the store name.";
    return;
  }
  saving.value = true;
  try {
    const res = await csrfFetch("/admin/api/store-settings", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ...form, version: loaded.value.version }),
    });
    if (!res.ok) {
      const { message, code } = await readError(res, "Could not save the store details.");
      saveError.value = message;
      if (code === "changed") {
        // Someone else saved. Keep what this admin typed, and take the stored version so the
        // next save goes through; Undo changes shows the other admin's details.
        const fresh = await fetch("/admin/api/store-settings", {
          headers: { Accept: "application/json" },
        }).catch(() => null);
        if (fresh?.ok) {
          const stored = await fresh.json();
          // Take theirs for every box this admin left alone, so the next Save only carries
          // this admin's own edits and can't quietly undo the other admin's.
          const both = [];
          for (const f of FIELDS) {
            const edited = form[f] !== loaded.value[f];
            if (!edited) form[f] = stored[f] ?? "";
            else if (stored[f] !== loaded.value[f] && stored[f] !== form[f]) both.push(LABELS[f]);
          }
          loaded.value = stored;
          setStoreSettings(stored);
          saveError.value = both.length
            ? "Someone else saved the store details while you were editing, and also changed " +
              both.join(" and ") +
              ". The form shows their other changes with yours: Save keeps yours, Undo changes shows all of theirs."
            : "Someone else saved the store details while you were editing. The form now shows " +
              "their changes with yours: press Save to keep yours too.";
        } else {
          // Without the stored version every Save would be refused the same way.
          needsReload.value = true;
          saveError.value =
            "Someone else saved the store details while you were editing, and theirs couldn't be " +
            "loaded. Reload the page, then make your changes again.";
        }
      }
      return;
    }
    apply(await res.json());
    savedNotice.value = "Saved. Other open screens show the change when they next load a page.";
  } catch {
    saveError.value = "Could not reach the server. Check the connection and save again.";
  } finally {
    saving.value = false;
  }
}

onMounted(load);
</script>
