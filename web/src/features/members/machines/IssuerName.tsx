import { KeyRound } from 'lucide-react';
import { ProductName } from '@/ui';
import { providerLabels } from './labels';

/** Who signs the tokens a trust rule accepts: GitHub Actions with its logo, or a custom issuer. */
export function IssuerName({ provider }: { provider: keyof typeof providerLabels }) {
  return (
    <ProductName
      product={provider === 'github' ? 'github' : undefined}
      icon={<KeyRound size={16} strokeWidth={1.8} aria-hidden />}
    >
      {providerLabels[provider]}
    </ProductName>
  );
}
