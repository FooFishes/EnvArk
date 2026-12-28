import type { QueryClient } from '@tanstack/react-query';
import { getMeOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { User } from '@/api/gen/types.gen';

/**
 * The own account as it is now: whether changes want a new proof of identity
 * depends on the time, so the cache cannot tell. Undefined when the server
 * does not answer; the change itself then says what is wrong.
 */
export async function freshUser(qc: QueryClient): Promise<User | undefined> {
  try {
    return (await qc.fetchQuery({ ...getMeOptions(), staleTime: 0 })).user;
  } catch {
    return undefined;
  }
}
