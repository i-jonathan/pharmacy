<template>
  <Transition name="fade">
    <div
      v-if="session.signedOut"
      class="fixed inset-0 z-[80] flex items-center justify-center bg-neutral-950/55 p-4 backdrop-blur-sm"
      role="presentation"
    >
      <section
        ref="panel"
        class="w-full max-w-md rounded-xl border border-border bg-card p-5 shadow-2xl sm:p-6"
        role="alertdialog"
        aria-modal="true"
        aria-labelledby="signed-out-title"
        aria-describedby="signed-out-description"
        tabindex="-1"
        @keydown.tab="keepFocus"
      >
        <div class="mb-4 flex items-start gap-3">
          <span class="grid h-10 w-10 shrink-0 place-items-center rounded-full bg-amber-100 dark:bg-amber-900/30">
            <LogIn :size="20" class="text-amber-700 dark:text-amber-300" aria-hidden="true" />
          </span>
          <div>
            <h2 id="signed-out-title" class="text-base font-semibold">You've been signed out</h2>
            <p id="signed-out-description" class="mt-1 text-sm leading-5 text-muted-foreground">
              Sign in again in a new tab, then come back and press Continue. What's on this screen is kept.
            </p>
          </div>
        </div>
        <p
          v-if="error"
          class="mb-4 rounded-md border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive"
          role="alert"
        >
          {{ error }}
        </p>
        <div class="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
          <Button variant="outline" as="a" href="/user/login" target="_blank" rel="noopener">
            Sign in
          </Button>
          <Button :disabled="checking" @click="carryOn">
            {{ checking ? "Checking..." : "Continue" }}
          </Button>
        </div>
      </section>
    </div>
  </Transition>
</template>

<script setup>
import { nextTick, ref, watch } from "vue";
import { LogIn } from "lucide-vue-next";
import { Button } from "@/components/ui/button";
import { session, checkSignedIn } from "../lib/session.js";
import { usePermissions, useUser } from "../composables/usePermissions.js";

const { permissions } = usePermissions();
const user = useUser();
const panel = ref(null);
const checking = ref(false);
const error = ref("");

watch(
  () => session.signedOut,
  async (signedOut) => {
    error.value = "";
    if (signedOut) {
      await nextTick();
      panel.value?.focus();
    }
  },
);

// keepFocus keeps Tab inside the notice: the screen behind it can't do anything while signed out.
function keepFocus(event) {
  const buttons = [...(panel.value?.querySelectorAll("a, button:not([disabled])") || [])];
  if (!buttons.length) return;
  const first = buttons[0];
  const last = buttons[buttons.length - 1];
  const inside = buttons.includes(document.activeElement);
  if (event.shiftKey && (document.activeElement === first || !inside)) {
    event.preventDefault();
    last.focus();
  } else if (!event.shiftKey && (document.activeElement === last || !inside)) {
    event.preventDefault();
    first.focus();
  }
}

// Continue checks that this browser is signed in again and takes the permissions it has now,
// so buttons a changed role allows or forbids show correctly without reloading the page. If
// someone else signed in, this screen is the first person's: reload it as the new one.
async function carryOn() {
  checking.value = true;
  error.value = "";
  try {
    const current = await checkSignedIn();
    if (!current) {
      error.value = "Still signed out. Sign in in the new tab first.";
      return;
    }
    if (current.user.id !== user.value?.id) {
      window.location.reload();
      return;
    }
    permissions.value = current.permissions;
    user.value = current.user;
  } catch (e) {
    error.value = e.message;
  } finally {
    checking.value = false;
  }
}
</script>
