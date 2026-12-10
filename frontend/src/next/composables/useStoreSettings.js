// The pharmacy's own details (T-030): its name on every screen and slip, and the address, phone
// and footer printed on receipts. The server hands them to the page (window.__STORE__); the
// Store settings form replaces them after a save, so this screen shows the change at once.
// Other open screens see it on their next page load.

import { readonly, ref } from "vue";

const DEFAULT_NAME = "Pharmacy";

function fromServer(value) {
  const s = value || {};
  return {
    name: s.name || DEFAULT_NAME,
    address: s.address || "",
    phone: s.phone || "",
    receipt_footer: s.receipt_footer ?? "",
  };
}

const store = ref(fromServer(typeof window === "undefined" ? null : window.__STORE__));

export function setStoreSettings(value) {
  store.value = fromServer(value);
}

// currentStore is for code outside components (the receipt and health slip builders).
export function currentStore() {
  return store.value;
}

export function useStoreSettings() {
  return { store: readonly(store), setStoreSettings };
}
