# Vendored JavaScript

## ethers.umd.min.js

- Package: `ethers` 6.13.5 (MIT), file `package/dist/ethers.umd.min.js`, unmodified
- Source: the official npm tarball https://registry.npmjs.org/ethers/-/ethers-6.13.5.tgz
- Tarball sha512 (base64): `+knKNieu5EKRThQJWwqaJ10a6HE9sSehGeqWN65//wE7j47ZpFhKAnHB/JJFibwwg61I/koxaPsXbXpD/skNOQ==`
  - Verified 2026-12-05: equal to `dist.integrity` published at
    https://registry.npmjs.org/ethers/6.13.5 (`sha512-+knKNieu5EKR...skNOQ==`).
- File SRI: `sha384-NRAZj94DQk3dgtsOZzVYHbYVV1DFkF5QhL5RRxF0ILZLi6OQ7CsMlun748D42JbO`
  (the `integrity` attribute of its `<script>` tag in `../index.html`)

Served from this directory only - no CDN. Used by `../sale.js` (Buy QWD).

To update: download the new tarball from registry.npmjs.org, compare its sha512
with the `dist.integrity` npm publishes, extract `package/dist/ethers.umd.min.js`
here, recompute the SRI with
`echo "sha384-$(openssl dgst -sha384 -binary ethers.umd.min.js | openssl base64 -A)"`,
and update the `integrity` attribute and this note.
