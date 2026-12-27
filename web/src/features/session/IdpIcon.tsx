import { LogIn } from 'lucide-react';
import { identityProduct, ProductLogo } from '@/ui';

/** On a button that goes to an identity provider: the logo of the product its name speaks of. */
export function IdpIcon({ name }: { name: string }) {
  const product = identityProduct(name);
  return product ? <ProductLogo product={product} /> : <LogIn size={15} strokeWidth={2.2} aria-hidden />;
}
