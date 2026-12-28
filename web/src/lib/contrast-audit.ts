export interface OklchColor {
	l: number;
	c: number;
	h: number;
	alpha: number;
}

export interface LinearRgb {
	r: number;
	g: number;
	b: number;
}

export interface ParsedThemeTokens {
	light: Record<string, OklchColor>;
	dark: Record<string, OklchColor>;
}

export interface ContrastFailure {
	mode: 'light' | 'dark';
	rule: string;
	actual: number;
	minimum: number;
}

export interface GamutFailure {
	mode: 'light' | 'dark';
	token: string;
	rgb: LinearRgb;
}

export interface AuditReport {
	gamutFailures: GamutFailure[];
	contrastFailures: ContrastFailure[];
}

const OKLCH_RE = /^oklch\(\s*([^)]+)\s*\)$/i;
const VAR_RE = /^var\(\s*--([a-z0-9-]+)\s*\)$/i;

function parseOklchLiteral(raw: string): OklchColor | null {
	const match = raw.trim().match(OKLCH_RE);
	if (!match?.[1]) return null;
	const [coordsPart, alphaPart] = match[1].split('/').map((part) => part.trim());
	const coords = coordsPart?.split(/\s+/) ?? [];
	if (coords.length !== 3) return null;
	const l = Number(coords[0]);
	const c = Number(coords[1]);
	const h = Number(coords[2]);
	if ([l, c, h].some((n) => Number.isNaN(n))) return null;
	let alpha = 1;
	if (alphaPart) {
		alpha = alphaPart.endsWith('%')
			? Number(alphaPart.slice(0, -1)) / 100
			: Number(alphaPart);
		if (Number.isNaN(alpha)) return null;
	}
	return { l, c, h, alpha };
}

function splitLightDark(raw: string): [string, string] | null {
	const trimmed = raw.trim();
	if (!trimmed.toLowerCase().startsWith('light-dark(') || !trimmed.endsWith(')')) {
		return null;
	}
	const inner = trimmed.slice('light-dark('.length, -1);
	let depth = 0;
	for (let i = 0; i < inner.length; i += 1) {
		const ch = inner[i];
		if (ch === '(') depth += 1;
		else if (ch === ')') depth -= 1;
		else if (ch === ',' && depth === 0) {
			return [inner.slice(0, i).trim(), inner.slice(i + 1).trim()];
		}
	}
	return null;
}

function extractTopLevelBlock(css: string, selector: string): string | null {
	const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
	const startRegex = new RegExp(`(^|\\n)\\s*${escaped}\\s*\\{`, 'g');
	let lastMatch: RegExpExecArray | null = null;
	for (const match of css.matchAll(startRegex)) {
		lastMatch = match;
	}
	if (!lastMatch) return null;

	const openIdx = lastMatch.index + lastMatch[0].length - 1;
	let depth = 0;
	for (let i = openIdx; i < css.length; i += 1) {
		const ch = css[i];
		if (ch === '{') depth += 1;
		else if (ch === '}') {
			depth -= 1;
			if (depth === 0) {
				return css.slice(openIdx + 1, i);
			}
		}
	}
	return null;
}

function stripNestedBlocks(block: string): string {
	let result = '';
	let depth = 0;
	for (let i = 0; i < block.length; i += 1) {
		const ch = block[i];
		if (ch === '{') {
			depth += 1;
			continue;
		}
		if (ch === '}') {
			depth = Math.max(0, depth - 1);
			continue;
		}
		if (depth === 0) {
			result += ch;
		}
	}
	return result;
}

function parseRawDeclarations(block: string): Record<string, string> {
	const stripped = stripNestedBlocks(block).replace(/\/\*[\s\S]*?\*\//g, '');
	const out: Record<string, string> = {};
	const re = /--([a-z0-9-]+)\s*:\s*([^;]+);/g;
	for (const match of stripped.matchAll(re)) {
		const name = match[1];
		const value = match[2]?.trim();
		if (name && value) {
			out[name] = value;
		}
	}
	return out;
}

/**
 * Parses OKLCH semantic tokens from either Baseline `light-dark(...)` inside `:root`
 * or traditional `:root` + `.dark` CSS blocks, resolving `var(--token)` aliases.
 */
export function parseThemeTokens(css: string): ParsedThemeTokens {
	const rootBlock = extractTopLevelBlock(css, ':root');
	if (!rootBlock) {
		throw new Error('Missing :root CSS block');
	}
	const darkBlock = extractTopLevelBlock(css, '.dark');

	const rootDecls = parseRawDeclarations(rootBlock);
	const darkDecls = darkBlock ? parseRawDeclarations(darkBlock) : {};

	const lightRaw: Record<string, string> = {};
	const darkRaw: Record<string, string> = {};

	for (const [name, value] of Object.entries(rootDecls)) {
		const pair = splitLightDark(value);
		if (pair) {
			lightRaw[name] = pair[0];
			darkRaw[name] = pair[1];
		} else {
			lightRaw[name] = value;
			darkRaw[name] = value;
		}
	}

	for (const [name, value] of Object.entries(darkDecls)) {
		darkRaw[name] = value;
	}

	const resolveMap = (rawMap: Record<string, string>): Record<string, OklchColor> => {
		const resolved: Record<string, OklchColor> = {};
		const resolveKey = (key: string, stack = new Set<string>()): OklchColor | null => {
			if (resolved[key]) return resolved[key];
			if (stack.has(key)) return null;
			const raw = rawMap[key];
			if (!raw) return null;
			const direct = parseOklchLiteral(raw);
			if (direct) {
				resolved[key] = direct;
				return direct;
			}
			const varMatch = raw.match(VAR_RE);
			if (varMatch?.[1]) {
				stack.add(key);
				const target = resolveKey(varMatch[1], stack);
				if (target) {
					resolved[key] = target;
					return target;
				}
			}
			return null;
		};
		for (const key of Object.keys(rawMap)) {
			resolveKey(key);
		}
		return resolved;
	};

	return {
		light: resolveMap(lightRaw),
		dark: resolveMap(darkRaw),
	};
}

export function oklchToLinearSrgb(color: OklchColor): LinearRgb {
	const hRad = (color.h * Math.PI) / 180;
	const a = color.c * Math.cos(hRad);
	const b = color.c * Math.sin(hRad);

	const lPrime = color.l + 0.3963377774 * a + 0.2158037573 * b;
	const mPrime = color.l - 0.1055613458 * a - 0.0638541728 * b;
	const sPrime = color.l - 0.0894841775 * a - 1.2914855480 * b;

	const l = lPrime * lPrime * lPrime;
	const m = mPrime * mPrime * mPrime;
	const s = sPrime * sPrime * sPrime;

	return {
		r: +4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
		g: -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
		b: -0.0041960863 * l - 0.7034186147 * m + 1.7076147010 * s,
	};
}

function clamp01(value: number): number {
	return Math.min(1, Math.max(0, value));
}

function linearToSrgb(channel: number): number {
	const clamped = clamp01(channel);
	return clamped <= 0.0031308 ? 12.92 * clamped : 1.055 * clamped ** (1 / 2.4) - 0.055;
}

function srgbToLinear(channel: number): number {
	const clamped = clamp01(channel);
	return clamped <= 0.04045 ? clamped / 12.92 : ((clamped + 0.055) / 1.055) ** 2.4;
}

export function compositeSrgb(fg: LinearRgb, bg: LinearRgb, alpha: number): LinearRgb {
	const r = alpha * linearToSrgb(fg.r) + (1 - alpha) * linearToSrgb(bg.r);
	const g = alpha * linearToSrgb(fg.g) + (1 - alpha) * linearToSrgb(bg.g);
	const b = alpha * linearToSrgb(fg.b) + (1 - alpha) * linearToSrgb(bg.b);
	return { r: srgbToLinear(r), g: srgbToLinear(g), b: srgbToLinear(b) };
}

export function compositeLinear(fg: LinearRgb, bg: LinearRgb, alpha: number): LinearRgb {
	return {
		r: alpha * clamp01(fg.r) + (1 - alpha) * clamp01(bg.r),
		g: alpha * clamp01(fg.g) + (1 - alpha) * clamp01(bg.g),
		b: alpha * clamp01(fg.b) + (1 - alpha) * clamp01(bg.b),
	};
}

export function relativeLuminance(rgb: LinearRgb): number {
	return 0.2126 * clamp01(rgb.r) + 0.7152 * clamp01(rgb.g) + 0.0722 * clamp01(rgb.b);
}

export function contrastRatio(a: LinearRgb, b: LinearRgb): number {
	const la = relativeLuminance(a);
	const lb = relativeLuminance(b);
	return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

function resolveColorOnSurface(
	color: OklchColor,
	surface: LinearRgb,
): LinearRgb {
	const linear = oklchToLinearSrgb(color);
	return color.alpha < 1 ? compositeLinear(linear, surface, color.alpha) : linear;
}

/**
 * Runs the Muoi WCAG 2.2 AA & sRGB gamut verification gate against a CSS token sheet.
 */
export function auditMuoiTokens(css: string): AuditReport {
	const parsed = parseThemeTokens(css);
	const gamutFailures: GamutFailure[] = [];
	const contrastFailures: ContrastFailure[] = [];

	const checkPair = (
		mode: 'light' | 'dark',
		rule: string,
		a: LinearRgb,
		b: LinearRgb,
		minimum: number,
	) => {
		const actual = Number(contrastRatio(a, b).toFixed(2));
		if (actual < minimum) {
			contrastFailures.push({ mode, rule, actual, minimum });
		}
	};

	for (const mode of ['light', 'dark'] as const) {
		const tokens = parsed[mode];
		const required = (name: string): OklchColor => {
			const token = tokens[name];
			if (!token) {
				throw new Error(`Missing required OKLCH token --${name} in ${mode} mode`);
			}
			return token;
		};

		// 1. Check sRGB gamut for every opaque OKLCH token
		for (const [name, color] of Object.entries(tokens)) {
			if (color.alpha < 1) continue;
			const rgb = oklchToLinearSrgb(color);
			const outOfGamut =
				rgb.r < -1e-3 ||
				rgb.r > 1.001 ||
				rgb.g < -1e-3 ||
				rgb.g > 1.001 ||
				rgb.b < -1e-3 ||
				rgb.b > 1.001;
			if (outOfGamut) {
				gamutFailures.push({ mode, token: name, rgb });
			}
		}

		const bg = oklchToLinearSrgb(required('background'));
		const fg = oklchToLinearSrgb(required('foreground'));
		const card = oklchToLinearSrgb(required('card'));
		const cardFg = oklchToLinearSrgb(required('card-foreground'));
		const popover = oklchToLinearSrgb(required('popover'));
		const popoverFg = oklchToLinearSrgb(required('popover-foreground'));
		const primary = oklchToLinearSrgb(required('primary'));
		const primaryFg = oklchToLinearSrgb(required('primary-foreground'));
		const secondary = oklchToLinearSrgb(required('secondary'));
		const secondaryFg = oklchToLinearSrgb(required('secondary-foreground'));
		const muted = oklchToLinearSrgb(required('muted'));
		const mutedFg = oklchToLinearSrgb(required('muted-foreground'));
		const accent = oklchToLinearSrgb(required('accent'));
		const accentFg = oklchToLinearSrgb(required('accent-foreground'));
		const destructive = oklchToLinearSrgb(required('destructive'));
		const destructiveText = oklchToLinearSrgb(
			tokens['destructive-text'] ?? required('destructive'),
		);
		const ring = resolveColorOnSurface(required('ring'), card);

		// 2. Core text pairings (>= 4.5:1 WCAG 2.2 AA)
		checkPair(mode, 'foreground on background', fg, bg, 4.5);
		checkPair(mode, 'card-foreground on card', cardFg, card, 4.5);
		checkPair(mode, 'popover-foreground on popover', popoverFg, popover, 4.5);
		checkPair(mode, 'primary-foreground on primary', primaryFg, primary, 4.5);
		checkPair(
			mode,
			'primary-foreground on primary/80 hover',
			primaryFg,
			compositeSrgb(primary, card, 0.8),
			4.5,
		);
		checkPair(mode, 'secondary-foreground on secondary', secondaryFg, secondary, 4.5);
		checkPair(mode, 'accent-foreground on accent', accentFg, accent, 4.5);
		checkPair(mode, 'muted-foreground on background', mutedFg, bg, 4.5);
		checkPair(mode, 'muted-foreground on card', mutedFg, card, 4.5);
		checkPair(mode, 'muted-foreground on muted', mutedFg, muted, 4.5);

		// 3. Destructive text on solid surfaces and soft luma tinted button surfaces
		checkPair(mode, 'destructive-text on background', destructiveText, bg, 4.5);
		checkPair(mode, 'destructive-text on card', destructiveText, card, 4.5);
		const softAlpha = mode === 'light' ? 0.1 : 0.2;
		checkPair(
			mode,
			`destructive-text on destructive/${softAlpha * 100} (rest)`,
			destructiveText,
			compositeLinear(destructive, card, softAlpha),
			4.5,
		);
		const hoverAlpha = mode === 'light' ? 0.2 : 0.3;
		checkPair(
			mode,
			`destructive-text on destructive/${hoverAlpha * 100} (hover)`,
			destructiveText,
			compositeLinear(destructive, card, hoverAlpha),
			4.5,
		);

		// 4. Focus ring & input boundary (>= 3.0:1 WCAG 2.2 SC 1.4.11)
		checkPair(mode, 'ring on card', ring, card, 3.0);
		if (tokens['input-border']) {
			const inputBorder = resolveColorOnSurface(tokens['input-border'], card);
			checkPair(mode, 'input-border on card', inputBorder, card, 3.0);
		}

		// 5. Switch unchecked track (foreground/45) vs surface & thumb (>= 3.0:1)
		for (const [surfaceName, surface] of [
			['background', bg],
			['card', card],
			['muted', muted],
		] as const) {
			const track = compositeSrgb(fg, surface, 0.45);
			checkPair(mode, `switch track on ${surfaceName}`, track, surface, 3.0);
			checkPair(mode, `switch thumb on track (${surfaceName})`, bg, track, 3.0);
		}

		// 6. Optional brand link, surface, sidebar & chart tokens when declared
		if (tokens['surface']) {
			const surface = oklchToLinearSrgb(tokens['surface']);
			checkPair(mode, 'foreground on surface', fg, surface, 4.5);
			checkPair(mode, 'muted-foreground on surface', mutedFg, surface, 4.5);
		}
		if (tokens['brand']) {
			const brand = oklchToLinearSrgb(tokens['brand']);
			checkPair(mode, 'brand on background', brand, bg, 4.5);
			checkPair(mode, 'brand on card', brand, card, 4.5);
			checkPair(mode, 'primary-foreground on brand', primaryFg, brand, 4.5);
			if (tokens['surface']) {
				const surface = oklchToLinearSrgb(tokens['surface']);
				checkPair(mode, 'brand on surface', brand, surface, 4.5);
			}
			if (tokens['brand-hover']) {
				const brandHover = oklchToLinearSrgb(tokens['brand-hover']);
				checkPair(mode, 'primary-foreground on brand-hover', primaryFg, brandHover, 4.5);
			}
			if (tokens['brand-text']) {
				const brandText = oklchToLinearSrgb(tokens['brand-text']);
				checkPair(mode, 'brand-text on brand/12', brandText, compositeLinear(brand, card, 0.12), 4.5);
				checkPair(mode, 'brand-text on brand/20', brandText, compositeLinear(brand, card, 0.2), 4.5);
			}
		}
		if (tokens['status-live'] && tokens['status-live-text']) {
			const statusLive = oklchToLinearSrgb(tokens['status-live']);
			const statusLiveText = oklchToLinearSrgb(tokens['status-live-text']);
			checkPair(mode, 'status-live-text on card', statusLiveText, card, 4.5);
			checkPair(mode, 'status-live-text on secondary', statusLiveText, secondary, 4.5);
			checkPair(mode, 'status-live-text on status-live/12', statusLiveText, compositeLinear(statusLive, card, 0.12), 4.5);
			checkPair(mode, 'status-live-text on status-live/20', statusLiveText, compositeLinear(statusLive, card, 0.2), 4.5);
		}
		if (tokens['chart-3'] && tokens['warning-text']) {
			const chart3 = oklchToLinearSrgb(tokens['chart-3']);
			const warningText = oklchToLinearSrgb(tokens['warning-text']);
			checkPair(mode, 'warning-text on card', warningText, card, 4.5);
			checkPair(mode, 'warning-text on secondary', warningText, secondary, 4.5);
			checkPair(mode, 'warning-text on chart-3/12', warningText, compositeLinear(chart3, card, 0.12), 4.5);
			checkPair(mode, 'warning-text on chart-3/20', warningText, compositeLinear(chart3, card, 0.2), 4.5);
		}
		if (tokens['sidebar'] && tokens['sidebar-foreground']) {
			const sidebar = oklchToLinearSrgb(tokens['sidebar']);
			const sidebarFg = oklchToLinearSrgb(tokens['sidebar-foreground']);
			checkPair(mode, 'sidebar-foreground on sidebar', sidebarFg, sidebar, 4.5);
		}
		for (const chartKey of ['chart-1', 'chart-2', 'chart-3', 'chart-4', 'chart-5'] as const) {
			const chart = tokens[chartKey];
			if (chart) {
				const chartRgb = oklchToLinearSrgb(chart);
				checkPair(mode, `${chartKey} on card`, chartRgb, card, 3.0);
				checkPair(mode, `foreground on ${chartKey}/12 pill`, fg, compositeLinear(chartRgb, card, 0.12), 4.5);
			}
		}
		for (const syntaxKey of [
			'syntax-keyword',
			'syntax-string',
			'syntax-number',
			'syntax-comment',
			'syntax-function',
			'syntax-type',
			'syntax-tag',
		] as const) {
			const syn = tokens[syntaxKey];
			if (syn) {
				const synRgb = oklchToLinearSrgb(syn);
				checkPair(mode, `${syntaxKey} on card`, synRgb, card, 4.5);
				checkPair(mode, `${syntaxKey} on muted`, synRgb, muted, 4.5);
				if (tokens['surface']) {
					checkPair(mode, `${syntaxKey} on surface`, synRgb, oklchToLinearSrgb(tokens['surface']), 4.5);
				}
			}
		}
	}

	return { gamutFailures, contrastFailures };
}
