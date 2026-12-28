import { HttpResponse, http } from 'msw';
import type { FieldError, Problem } from '@/api/gen/types.gen';
import { server } from './setup';

export interface SentRequest {
  method: string;
  path: string;
  /** The parsed JSON body; undefined when the request has none. */
  body: unknown;
}

/**
 * Records the requests the console sends to an endpoint and leaves the answer
 * to the next handler. A request is in the list before it is answered, so it
 * can be asserted as soon as the page shows the result. Call it after the
 * `server.use` that answers the same endpoint: later handlers come first.
 */
export function recordRequests(method: 'post' | 'put' | 'patch' | 'delete', path: string): SentRequest[] {
  const sent: SentRequest[] = [];
  server.use(
    http[method](path, async ({ request }) => {
      const text = await request.clone().text();
      sent.push({
        method: request.method,
        path: new URL(request.url).pathname,
        body: text ? JSON.parse(text) : undefined,
      });
      return undefined;
    }),
  );
  return sent;
}

/** An error answer, as the server sends it. */
export function problem(status: number, code: string, ...errors: FieldError[]) {
  const body: Problem = { status, code, title: code, errors };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

/** A 422 answer with field errors. */
export function validationFailed(...errors: FieldError[]) {
  return problem(422, 'validation_failed', ...errors);
}
