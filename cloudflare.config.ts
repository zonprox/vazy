import { bindings, defineConfig, defineContainer, exports } from "cf/config";
import * as entrypoint from "./cloudflare/worker.ts" with { type: "cf-worker" };

const WORKER_NAME = "vazy";

const vazyContainer = defineContainer({
  name: "vazy-runtime",
  image: {
    dockerfile: "./Dockerfile",
  },
  instanceType: "basic",
  maxInstances: 1,
  schedulingPolicy: "regional",
  rollout: {
    stepPercentage: 100,
  },
});

export default defineConfig({
  containers: [vazyContainer],
  worker: {
    name: WORKER_NAME,
    compatibilityDate: "2026-12-26",
    compatibilityFlags: ["nodejs_compat"],
    entrypoint,
    workersDev: false,
    assets: {
      notFoundHandling: "single-page-application",
      runWorkerFirst: ["/*", "!/assets/*"],
    },
    exports: {
      VazyRuntimeDO: exports.durableObject({
        storage: "sqlite",
        container: vazyContainer,
      }),
      R2StateGateway: exports.worker(),
    },
    env: {
      ASSETS: bindings.assets(),
      VAZY_RUNTIME: bindings.durableObject({
        worker: WORKER_NAME,
        exportName: "VazyRuntimeDO",
      }),
      VAZY_STATE: bindings.r2({
        name: "vazy-state",
      }),
      VAZY_MASTER_KEY: bindings.secret(),
      TURNSTILE_SECRET: bindings.secret(),
      TURNSTILE_SITE_KEY: bindings.text(""),
      VAZY_TURNSTILE_HOSTNAMES: bindings.text(""),
      VAZY_ALLOWED_ORIGINS: bindings.text(""),
      VAZY_PUBLIC_BASE_URL: bindings.text(""),
      VAZY_TZ: bindings.text("Asia/Ho_Chi_Minh"),
      VAZY_AI_GATEWAY_URL: bindings.text(""),
      VAZY_ALLOW_MIC_RECORDING: bindings.text("false" as string),
    },
  },
});
