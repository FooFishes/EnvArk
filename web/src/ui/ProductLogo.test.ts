import { describe, expect, it } from 'vitest';
import { identityProduct } from './ProductLogo';

describe('identityProduct', () => {
  it.each([
    ['Authentik', 'authentik'],
    ['公司Keycloak', 'keycloak'],
    ['Microsoft Entra ID', 'microsoft'],
    ['google workspace', 'google'],
  ])('finds the product in %s', (name, product) => {
    expect(identityProduct(name)).toBe(product);
  });

  it.each(['公司账号', 'Googleplex', '', undefined])('finds none in %s', (name) => {
    expect(identityProduct(name)).toBeUndefined();
  });
});
