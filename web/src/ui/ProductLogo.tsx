import type { ReactNode } from 'react';
import auth0 from './logos/auth0.svg';
import authelia from './logos/authelia.svg';
import authentik from './logos/authentik.svg';
import claude from './logos/claude.svg';
import cloudflare from './logos/cloudflare.svg';
import cursor from './logos/cursor.svg';
import github from './logos/github.svg';
import gitlab from './logos/gitlab.svg';
import google from './logos/google.svg';
import jenkins from './logos/jenkins.svg';
import keycloak from './logos/keycloak.svg';
import microsoft from './logos/microsoft.svg';
import okta from './logos/okta.svg';
import openai from './logos/openai.svg';
import postgres from './logos/postgres.svg';
import redis from './logos/redis.svg';
import s3 from './logos/s3.svg';
import styles from './ProductLogo.module.css';

const logos = {
  auth0,
  authelia,
  authentik,
  claude,
  cloudflare,
  cursor,
  github,
  gitlab,
  google,
  jenkins,
  keycloak,
  microsoft,
  okta,
  openai,
  postgres,
  redis,
  s3,
};

export type Product = keyof typeof logos;

/** The logo of a third-party product. Decorative: its name always stands beside it. */
export function ProductLogo({ product, size = 16 }: { product: Product; size?: number }) {
  return <img src={logos[product]} width={size} height={size} alt="" className={styles.logo} />;
}

/** A product's name with its logo, or with `icon` when it is no particular product. */
export function ProductName({
  product,
  icon,
  children,
}: {
  product?: Product;
  icon?: ReactNode;
  children: ReactNode;
}) {
  return (
    <span className={styles.product}>
      {product ? <ProductLogo product={product} /> : icon}
      <span>{children}</span>
    </span>
  );
}

/** Words that name an identity provider's product; administrators name providers freely. */
const providerWords: [RegExp, Product][] = [
  [/\bauthentik\b/i, 'authentik'],
  [/\bkeycloak\b/i, 'keycloak'],
  [/\bauthelia\b/i, 'authelia'],
  [/\bauth0\b/i, 'auth0'],
  [/\bokta\b/i, 'okta'],
  [/\bgitlab\b/i, 'gitlab'],
  [/\bgithub\b/i, 'github'],
  [/\bgoogle\b/i, 'google'],
  [/\b(microsoft|azure|entra)\b/i, 'microsoft'],
  [/\bcloudflare\b/i, 'cloudflare'],
];

/** The product an identity provider's name speaks of, such as 公司 Authentik; none for other names. */
export function identityProduct(name: string | undefined): Product | undefined {
  return name ? providerWords.find(([word]) => word.test(name))?.[1] : undefined;
}

const agentHosts: [string, Product][] = [
  ['claude.ai', 'claude'],
  ['claude.com', 'claude'],
  ['anthropic.com', 'claude'],
  ['chatgpt.com', 'openai'],
  ['openai.com', 'openai'],
  ['cursor.com', 'cursor'],
  ['cursor.sh', 'cursor'],
];

/**
 * The product an agent belongs to, by the host it proved to come from. Never
 * by its name: any program can call itself Claude, and a logo would vouch for it.
 */
export function agentProduct(host: string | undefined): Product | undefined {
  return host ? agentHosts.find(([h]) => host === h || host.endsWith(`.${h}`))?.[1] : undefined;
}
