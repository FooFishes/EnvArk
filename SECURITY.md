# Security policy

EnvArk stores secrets, private keys and signing keys, so we take vulnerability reports seriously.

## Reporting a vulnerability

Please **do not** open a public issue. Report privately through GitHub:
**Security → Report a vulnerability** on this repository
([direct link](https://github.com/FooFishes/EnvArk/security/advisories/new)).

Include what you can of:

- the affected component (server, console, `envark`, `envarkd`, SDK) and version or commit;
- steps to reproduce, or a proof of concept;
- the impact you expect, for example which data an attacker could read.

We aim to acknowledge reports within a few days, keep you informed while we work on a fix,
and credit you in the advisory unless you prefer otherwise.

## Supported versions

EnvArk is pre-release. Fixes land on `main`; there are no maintained release branches yet.

## Scope

In scope: anything that lets someone read or change data they should not, bypass authentication,
approvals or audit logging, recover key material, or break the isolation between organizations
and projects.

Out of scope: issues that need an already compromised server host or root key, denial of service
by resource exhaustion, and findings from automated scanners without a demonstrated impact.
