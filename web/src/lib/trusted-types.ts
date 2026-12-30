const TURNSTILE_SCRIPT_SRC =
  "https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit";

const GLOBAL_POLICY_SYMBOL = Symbol.for("vazy.trustedTypes.turnstile");

interface TrustedScriptURL {
  toString(): string;
}

interface TurnstilePolicy {
  createScriptURL(url: string): TrustedScriptURL;
}

interface TrustedTypesGlobal {
  createPolicy: (
    name: string,
    rules: {
      createScriptURL: (url: string) => string;
    },
  ) => TurnstilePolicy;
}

type GlobalWithPolicy = typeof globalThis & {
  [GLOBAL_POLICY_SYMBOL]?: TurnstilePolicy;
};

function getTurnstilePolicy(): TurnstilePolicy | null {
  if (typeof window === "undefined") {
    return null;
  }
  const tt = (window as unknown as { trustedTypes?: TrustedTypesGlobal }).trustedTypes;
  if (!tt) {
    return null;
  }
  const host = globalThis as GlobalWithPolicy;
  const cached = host[GLOBAL_POLICY_SYMBOL];
  if (cached) {
    return cached;
  }
  const policy = tt.createPolicy("vazy-turnstile", {
    createScriptURL: (candidate: string) => {
      if (candidate !== TURNSTILE_SCRIPT_SRC) {
        throw new TypeError(`Blocked untrusted Turnstile script URL: ${candidate}`);
      }
      return candidate;
    },
  });
  host[GLOBAL_POLICY_SYMBOL] = policy;
  return policy;
}

export function createTurnstileScriptURL(url: string): string {
  if (url !== TURNSTILE_SCRIPT_SRC) {
    throw new TypeError(`Blocked untrusted Turnstile script URL: ${url}`);
  }
  const policy = getTurnstilePolicy();
  if (!policy) {
    return url;
  }
  return policy.createScriptURL(url) as unknown as string;
}

export { TURNSTILE_SCRIPT_SRC };
