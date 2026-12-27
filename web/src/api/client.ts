import { currentLocale } from '@/i18n';
import { IDLE_HEADER, userIdle } from './activity';
import { client } from './gen/client.gen';
import type { FieldError, Problem } from './gen/types.gen';

/** An error answer from the API, or a failure to reach it (status 0). */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly fields: FieldError[];

  constructor(status: number, code: string, detail: string, fields: FieldError[] = []) {
    super(detail || code);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.fields = fields;
  }

  /** The field error at a location such as "body.name", if any. */
  field(location: string): FieldError | undefined {
    return this.fields.find((f) => f.location === location);
  }
}

function isProblem(v: unknown): v is Problem {
  return typeof v === 'object' && v !== null && 'code' in v && 'status' in v;
}

export function toApiError(error: unknown, status?: number): ApiError {
  if (error instanceof ApiError) return error;
  if (isProblem(error)) return new ApiError(error.status, error.code, error.detail ?? '', error.errors ?? []);
  if (status === undefined || status === 0) return new ApiError(0, 'offline', String(error));
  return new ApiError(status, 'internal', typeof error === 'string' ? error : '');
}

client.setConfig({ baseUrl: '', credentials: 'same-origin', throwOnError: true });
client.interceptors.request.use((request) => {
  // Texts the server writes for the reader, such as the recovery kit, are in this language.
  request.headers.set('Accept-Language', currentLocale());
  if (userIdle()) request.headers.set(IDLE_HEADER, '1');
  return request;
});
client.interceptors.error.use((error, response) => toApiError(error, response?.status ?? 0));

export { client };
