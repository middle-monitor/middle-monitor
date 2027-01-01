import type { Config } from "./config.js";
import { ApiError, WriteNotAllowedError } from "./errors.js";

export type QueryValue = string | number | boolean | undefined;

export interface ApiResult<T = unknown> {
  data: T;
  // From X-Total-Count, on the paginated list endpoints only.
  total?: number;
}

// The two cached explain endpoints are POST but mutate nothing a caller owns,
// so they are the only writes this server performs.
const EXPLAIN_PATHS = [
  /^\/errors\/\d+\/explain$/,
  /^\/services\/results\/\d+\/explain$/,
];

export class MiddleMonitorClient {
  constructor(
    private readonly config: Config,
    private readonly fetchImpl: typeof fetch = fetch,
  ) {}

  async get<T = unknown>(path: string, params: Record<string, QueryValue> = {}): Promise<ApiResult<T>> {
    return this.request<T>("GET", path, params);
  }

  async explain<T = unknown>(path: string, params: Record<string, QueryValue> = {}): Promise<ApiResult<T>> {
    if (!EXPLAIN_PATHS.some((allowed) => allowed.test(path))) {
      throw new WriteNotAllowedError("POST", path);
    }
    return this.request<T>("POST", path, params);
  }

  private async request<T>(
    method: "GET" | "POST",
    path: string,
    params: Record<string, QueryValue>,
  ): Promise<ApiResult<T>> {
    const url = new URL(
      `/api/v1/organizations/${encodeURIComponent(this.config.orgSlug)}${path}`,
      this.config.baseUrl,
    );
    for (const [key, value] of Object.entries(params)) {
      if (value !== undefined) {
        url.searchParams.set(key, String(value));
      }
    }

    const response = await this.fetchImpl(url.toString(), {
      method,
      headers: {
        Authorization: `Bearer ${this.config.apiKey}`,
        Accept: "application/json",
      },
    });

    const body = await response.text();
    if (!response.ok) {
      throw new ApiError(method, path, response.status, body);
    }

    const total = response.headers.get("X-Total-Count");
    return {
      data: (body ? JSON.parse(body) : null) as T,
      total: total === null ? undefined : Number(total),
    };
  }
}
