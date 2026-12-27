import { Globe, HardDrive } from 'lucide-react';
import { ProductName } from '@/ui';
import { kindLabels, kindProducts, type TargetKind } from './labels';

/** What kind of storage a target is, with the product's logo or a plain icon. */
export function TargetKindName({ kind }: { kind: TargetKind }) {
  const Icon = kind === 'local' ? HardDrive : Globe;
  return (
    <ProductName product={kindProducts[kind]} icon={<Icon size={16} strokeWidth={1.8} aria-hidden />}>
      {kindLabels[kind]}
    </ProductName>
  );
}
