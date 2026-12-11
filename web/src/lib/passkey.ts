import {
  type AuthenticationResponseJSON,
  browserSupportsWebAuthn,
  type PublicKeyCredentialCreationOptionsJSON,
  type PublicKeyCredentialRequestOptionsJSON,
  type RegistrationResponseJSON,
  startAuthentication,
  startRegistration,
  WebAuthnError,
} from '@simplewebauthn/browser';
import { ApiError } from '@/api/client';

/**
 * The browser half of a Passkey ceremony. The server sends the options
 * (startPasskey*) and checks the answer; failures in between become
 * ApiErrors with client-side codes, so the shared messages apply.
 */

function ceremonyError(err: unknown): ApiError {
  if (err instanceof ApiError) return err;
  if (err instanceof WebAuthnError && err.code === 'ERROR_AUTHENTICATOR_PREVIOUSLY_REGISTERED')
    return new ApiError(0, 'passkey_exists', err.message);
  // NotAllowedError covers both a cancelled prompt and one that timed out.
  return new ApiError(0, 'passkey_cancelled', err instanceof Error ? err.message : String(err));
}

function requireSupport() {
  if (!browserSupportsWebAuthn()) throw new ApiError(0, 'passkey_unsupported', '');
}

/** Asks the browser to answer a login or reauth challenge with a bound Passkey. */
export async function answerWithPasskey(options: unknown): Promise<AuthenticationResponseJSON> {
  requireSupport();
  try {
    return await startAuthentication({ optionsJSON: options as PublicKeyCredentialRequestOptionsJSON });
  } catch (err) {
    throw ceremonyError(err);
  }
}

/** Asks the browser to create a new Passkey for this site. */
export async function createPasskeyCredential(options: unknown): Promise<RegistrationResponseJSON> {
  requireSupport();
  try {
    return await startRegistration({ optionsJSON: options as PublicKeyCredentialCreationOptionsJSON });
  } catch (err) {
    throw ceremonyError(err);
  }
}
