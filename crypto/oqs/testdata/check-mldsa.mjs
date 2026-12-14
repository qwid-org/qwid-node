// Cross-check the node's wallet derivation and signature vectors with Node's OpenSSL provider.
import assert from 'node:assert/strict';
import { createHash, createHmac, webcrypto } from 'node:crypto';
import { readFile } from 'node:fs/promises';

const { subtle } = webcrypto;
const { vectors } = JSON.parse(await readFile(new URL('kat.json', import.meta.url)));
for (const name of ['ML-DSA-44', 'ML-DSA-65', 'ML-DSA-87']) {
  const vector = vectors.find(v => v.scheme === name);
  assert.ok(vector, `Missing ${name} vector`);

  // First 32 bytes of HKDF-Expand-SHA512, matching GenerateKeyPairFromSeed.
  const seed = createHash('sha256').update('QWID key generation known answer v1: ' + name).digest();
  const xi = createHmac('sha512', seed).update('qwid-oqs-keygen-v1').update(Buffer.from([1])).digest().subarray(0, 32);
  const privateKey = await subtle.importKey('raw-seed', xi, name, true, ['sign']);
  const publicKey = await subtle.getPublicKey(privateKey, ['verify']);
  const raw = Buffer.from(await subtle.exportKey('raw-public', publicKey));
  assert.equal(createHash('sha256').update(raw).digest('hex'), vector.keygen_sha256, name + ' wallet derivation');

  const signer = await subtle.importKey('raw-public', Buffer.from(vector.pub_hex, 'hex'), name, false, ['verify']);
  const signature = Buffer.from(vector.sig_hex, 'hex');
  const message = Buffer.from(vector.msg_hex, 'hex');
  assert.ok(await subtle.verify(name, signer, signature, message), name + ' signature');
  signature[0] ^= 1;
  assert.equal(await subtle.verify(name, signer, signature, message), false, name + ' altered signature');
}
