// The OpenAPI generator uses the TypeScript compiler API, which TypeScript 7
// (native) no longer ships. The generator gets TypeScript 6 as its own
// dependency instead of sharing the project's TypeScript 7.
module.exports = {
  hooks: {
    readPackage(pkg) {
      if (pkg.name === '@hey-api/openapi-ts') {
        delete pkg.peerDependencies?.typescript;
        pkg.dependencies = { ...pkg.dependencies, typescript: '6.0.3' };
      }
      return pkg;
    },
  },
};
