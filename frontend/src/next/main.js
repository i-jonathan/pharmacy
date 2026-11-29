import { createApp } from "vue";
import App from "./App.vue";
import router from "./router.js";
import { installSessionWatch } from "./lib/session.js";

installSessionWatch();

createApp(App).use(router).mount("#next-app");
