type NavigatorWithUserAgentData = Navigator & {
  readonly userAgentData?: {
    readonly platform?: string;
  };
};

function detectApplePlatform(): boolean {
  if (typeof navigator === "undefined") return false;
  const uaPlatform = (navigator as NavigatorWithUserAgentData).userAgentData?.platform;
  const source = uaPlatform && uaPlatform.length > 0 ? uaPlatform : navigator.userAgent;
  return /mac|iphone|ipad|ipod/i.test(source);
}

const IS_APPLE_PLATFORM = detectApplePlatform();
const MOD_KEY_LABEL = IS_APPLE_PLATFORM ? "⌘" : "Ctrl";
const ENTER_KEY_LABEL = "↵";

export const SIDEBAR_SHORTCUT_KEYS: readonly [string, string] = [MOD_KEY_LABEL, "B"];
export const COMMAND_SHORTCUT_KEYS: readonly [string, string] = [MOD_KEY_LABEL, "K"];
export const SUBMIT_SHORTCUT_KEYS: readonly [string, string] = [MOD_KEY_LABEL, ENTER_KEY_LABEL];
