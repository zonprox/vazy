import type { AIProviderDTO, AIProviderType } from "@/lib/api";

export function resolveProviderType(provider: AIProviderDTO): AIProviderType {
  if (provider.provider_type) return provider.provider_type;
  if (
    provider.id === "gemini" ||
    provider.id === "openai" ||
    provider.id === "anthropic" ||
    provider.id === "ollama"
  ) {
    return provider.id;
  }
  return "openai_compatible";
}

export function isBuiltinProvider(provider: AIProviderDTO): boolean {
  if (provider.is_builtin !== undefined) return provider.is_builtin;
  return (
    provider.id === "gemini" ||
    provider.id === "openai" ||
    provider.id === "anthropic" ||
    provider.id === "ollama"
  );
}
