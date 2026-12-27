import type { LLMFormat } from "./api";

export interface LLMConnectionPreset {
  id: string;
  label: string;
  description: string;
  format: LLMFormat;
  base_url: string;
  model: string;
}

export const LLM_FORMAT_LABELS: Record<LLMFormat, string> = {
  openai: "OpenAI-compatible",
  anthropic: "Anthropic Messages",
  "openai-responses": "OpenAI Responses",
  ollama: "Ollama (local)",
};

export const LLM_FORMAT_HINTS: Record<LLMFormat, string> = {
  openai: "Standard /chat/completions endpoint used by most hosted and self-hosted providers.",
  anthropic: "Anthropic /v1/messages endpoint with x-api-key authentication.",
  "openai-responses": "OpenAI /responses endpoint for newer OpenAI models.",
  ollama: "Native Ollama /api/chat endpoint. API keys are optional for local endpoints.",
};

export function defaultBaseURL(format: string): string {
  switch (format) {
    case "anthropic":
      return "https://api.anthropic.com";
    case "ollama":
      return "http://127.0.0.1:11434";
    case "openai-responses":
    case "openai":
    default:
      return "https://api.openai.com/v1";
  }
}

// Presets only pre-fill connection fields. Models can always be fetched from the
// provider or typed manually; nothing is assumed to be installed or available.
export const LLM_CONNECTION_PRESETS: LLMConnectionPreset[] = [
  {
    id: "openai",
    label: "OpenAI (Chat Completions)",
    description: "OpenAI-hosted or OpenAI-compatible /chat/completions API.",
    format: "openai",
    base_url: "https://api.openai.com/v1",
    model: "",
  },
  {
    id: "openai-responses",
    label: "OpenAI (Responses API)",
    description: "OpenAI /responses API for models that support it.",
    format: "openai-responses",
    base_url: "https://api.openai.com/v1",
    model: "",
  },
  {
    id: "anthropic",
    label: "Anthropic",
    description: "Claude models through /v1/messages.",
    format: "anthropic",
    base_url: "https://api.anthropic.com",
    model: "",
  },
  {
    id: "deepseek",
    label: "DeepSeek",
    description: "DeepSeek OpenAI-compatible API.",
    format: "openai",
    base_url: "https://api.deepseek.com",
    model: "deepseek-chat",
  },
  {
    id: "openrouter",
    label: "OpenRouter",
    description: "One API key for many hosted models.",
    format: "openai",
    base_url: "https://openrouter.ai/api/v1",
    model: "",
  },
  {
    id: "qwen",
    label: "Qwen (DashScope)",
    description: "Alibaba DashScope OpenAI-compatible endpoint.",
    format: "openai",
    base_url: "https://dashscope-intl.aliyuncs.com/compatible-mode/v1",
    model: "",
  },
  {
    id: "kimi",
    label: "Moonshot / Kimi",
    description: "Moonshot OpenAI-compatible endpoint.",
    format: "openai",
    base_url: "https://api.moonshot.ai/v1",
    model: "",
  },
  {
    id: "zai",
    label: "Z.AI",
    description: "Z.AI OpenAI-compatible API.",
    format: "openai",
    base_url: "https://api.z.ai/api/paas/v4",
    model: "",
  },
  {
    id: "ollama",
    label: "Ollama (local)",
    description: "Local Ollama on this machine. No API key required.",
    format: "ollama",
    base_url: "http://127.0.0.1:11434",
    model: "",
  },
  {
    id: "custom",
    label: "Custom OpenAI-compatible",
    description: "Any /chat/completions server, local or remote.",
    format: "openai",
    base_url: "",
    model: "",
  },
];
