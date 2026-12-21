const TURNSTILE_SCRIPT_SRC =
  "https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit";

interface TrustedScriptURL {
  toString(): string;
}

interface TurnstilePolicy {
  createScriptURL(url: string): TrustedScriptURL;
}

interface TrustedTypesGlobal {
  getPolicy?: (name: string) => TurnstilePolicy | null;
  createPolicy: (
    name: string,
    rules: {
      createScriptURL: (url: string) => string;
    },
  ) => TurnstilePolicy;
}

let cachedPolicy: TurnstilePolicy | null | undefined;

export function getTurnstilePolicy(): TurnstilePolicy | null {
  if (typeof window === "undefined") {
    return null;
  }
  const tt = (window as unknown as { trustedTypes?: TrustedTypesGlobal }).trustedTypes;
  if (!tt) {
    return null;
  }
  if (cachedPolicy !== undefined) {
    return cachedPolicy;
  }
  const existing = tt.getPolicy?.("vazy-turnstile") ?? null;
  if (existing) {
    cachedPolicy = existing;
    return cachedPolicy;
  }
  try {
    cachedPolicy = tt.createPolicy("vazy-turnstile", {
      createScriptURL: (candidate: string) => {
        if (candidate !== TURNSTILE_SCRIPT_SRC) {
          throw new TypeError(`Blocked untrusted Turnstile script URL: ${candidate}`);
        }
        return candidate;
      },
    });
  } catch {
    cachedPolicy = tt.getPolicy?.("vazy-turnstile") ?? null;
  }
  return cachedPolicy;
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
