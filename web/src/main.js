import { createApp } from "vue";
import "element-plus/es/components/message/style/css";
import "element-plus/es/components/message-box/style/css";
import "element-plus/es/components/notification/style/css";
import "element-plus/theme-chalk/dark/css-vars.css";

import App from "./App.vue";
import { verifyCommunityIntegrity } from "./config/community.js";
import { initializePerformanceTier } from "./composables/usePerformanceTier.js";
import router from "./router/index.js";
import { initializeTheme } from "./stores/theme.js";
import { initializeDensityPreference } from "./utils/densityPreference.js";
import { initializeGlassIntensity, syncRootSdfCapabilityClass } from "./utils/liquidGlassSdfLens.js";
import "./styles/theme.css";
import "./styles/index.css";
import "./styles/list-standard.css";
import "./styles/liquid-glass.css";
import "./styles/liquid-glass-pages.css";
import "./styles/mobile-audit-fixes.css";
import "./styles/desktop-density.css";
import "./styles/element-admin.css";

// Install dialog defaults before the first non-login view mounts.
const removeOverlayGuard = router.beforeResolve(async (to) => {
  if (to.name === "login") return;
  const { applyGlobalOverlayDefaults } = await import("./utils/elementOverlayDefaults.js");
  applyGlobalOverlayDefaults();
  removeOverlayGuard();
});

initializeTheme();
initializeDensityPreference();
initializePerformanceTier();
initializeGlassIntensity();
syncRootSdfCapabilityClass();
verifyCommunityIntegrity();
const app = createApp(App)
  .directive("liquid-lens", {})
  .directive("liquid-specular", {})
  .use(router);
// Keep the initial loading/recovery UI until authentication and route imports settle.
router.isReady().then(() => {
  app.mount("#app");
}).catch(() => {
  window.dispatchEvent(new Event("icloud:startup-error"));
});
