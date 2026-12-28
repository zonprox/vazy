import { bindings, defineConfig, defineContainer, exports } from "cf/config";
import * as entrypoint from "./cloudflare/worker.ts" with { type: "cf-worker" };
import {
  CLOUDFLARE_COMPATIBILITY_DATE,
  CLOUDFLARE_OBSERVABILITY,
  FULLSTACK_WORKER_PATHS,
} from "./cloudflare/shared-config.ts";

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
  observability: {
    logs: {
      enabled: true,
    },
  },
});

export default defineConfig({
  containers: [vazyContainer],
  worker: {
    name: WORKER_NAME,
    compatibilityDate: CLOUDFLARE_COMPATIBILITY_DATE,
    compatibilityFlags: ["enable_ctx_exports"],
    entrypoint,
    workersDev: false,
    previewUrls: false,
    observability: CLOUDFLARE_OBSERVABILITY,
    assets: {
      notFoundHandling: "none",
      runWorkerFirst: [...FULLSTACK_WORKER_PATHS],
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
