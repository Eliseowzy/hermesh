// Hardware keystore (HUKS) + UserIAM root signing and EL2 file-key / notice-key envelope encryption:
//   - AES-256-GCM key `hermesh.file_key` wraps 32-byte EL2 secrets (`file-key.bin`, `notice-key.bin`)
//   - ECDSA P-256 key `hermesh.root.<profile>` signs OwnerDeviceCert / RootCert / MachineCert / Grant /
//     AdminCommand / Share / EraseOrder after explicit UserIAM auth token injection (HUKS_TAG_AUTH_TOKEN).

import { util } from '@kit.ArkTS';
import { fileIo } from '@kit.CoreFileKit';
import { cryptoFramework } from '@kit.CryptoArchitectureKit';
import { huks } from '@kit.UniversalKeystoreKit';
import { userAuth } from '@kit.UserAuthenticationKit';
import { bytesToHex, keyId, L, SignedEntryInput, SigningPayloadItem } from '../gen/hermesh_sdk';

const FILE_KEY_ALIAS: string = 'hermesh.file_key';
const ROOT_KEY_ALIAS: string = 'hermesh.root.default';
const TEST_ROOT_KEY_ALIAS: string = 'hermesh.root.e2etest';
const AAD_BYTES: Uint8Array = new Uint8Array([0x68, 0x65, 0x72, 0x6d, 0x65, 0x73, 0x68]); // "hermesh"

let huksStorageDir: string = '';
const rootKeyAliasCache: Map<string, string> = new Map<string, string>();

function makeParam(tag: huks.HuksTag, value: number | boolean | Uint8Array): huks.HuksParam {
  const p: huks.HuksParam = { tag: tag, value: value };
  return p;
}

function randomBytes(len: number): Uint8Array {
  const rand = cryptoFramework.createRandom();
  const blob = rand.generateRandomSync(len);
  return new Uint8Array(blob.data);
}

function wipeBytes(buf: Uint8Array): void {
  for (let i = 0; i < buf.length; i++) {
    buf[i] = 0;
  }
}

async function ensureAesWrapKey(): Promise<void> {
  const props: Array<huks.HuksParam> = [
    makeParam(huks.HuksTag.HUKS_TAG_ALGORITHM, huks.HuksKeyAlg.HUKS_ALG_AES),
    makeParam(huks.HuksTag.HUKS_TAG_KEY_SIZE, huks.HuksKeySize.HUKS_AES_KEY_SIZE_256),
    makeParam(
      huks.HuksTag.HUKS_TAG_PURPOSE,
      huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_ENCRYPT | huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_DECRYPT
    ),
    makeParam(huks.HuksTag.HUKS_TAG_BLOCK_MODE, huks.HuksCipherMode.HUKS_MODE_GCM),
    makeParam(huks.HuksTag.HUKS_TAG_PADDING, huks.HuksKeyPadding.HUKS_PADDING_NONE),
  ];
  const opts: huks.HuksOptions = { properties: props };
  let exists: boolean = false;
  try {
    exists = await huks.isKeyItemExist(FILE_KEY_ALIAS, { properties: [] });
  } catch {
    exists = false;
  }
  if (!exists) {
    await huks.generateKeyItem(FILE_KEY_ALIAS, opts);
  }
}

export async function huksWrapSecret(plain: Uint8Array): Promise<Uint8Array> {
  await ensureAesWrapKey();
  const nonce = randomBytes(12);
  const props: Array<huks.HuksParam> = [
    makeParam(huks.HuksTag.HUKS_TAG_ALGORITHM, huks.HuksKeyAlg.HUKS_ALG_AES),
    makeParam(huks.HuksTag.HUKS_TAG_KEY_SIZE, huks.HuksKeySize.HUKS_AES_KEY_SIZE_256),
    makeParam(huks.HuksTag.HUKS_TAG_PURPOSE, huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_ENCRYPT),
    makeParam(huks.HuksTag.HUKS_TAG_BLOCK_MODE, huks.HuksCipherMode.HUKS_MODE_GCM),
    makeParam(huks.HuksTag.HUKS_TAG_PADDING, huks.HuksKeyPadding.HUKS_PADDING_NONE),
    makeParam(huks.HuksTag.HUKS_TAG_NONCE, nonce),
    makeParam(huks.HuksTag.HUKS_TAG_ASSOCIATED_DATA, AAD_BYTES),
  ];
  const session = await huks.initSession(FILE_KEY_ALIAS, { properties: props });
  const finished = await huks.finishSession(session.handle, { properties: props, inData: plain });
  const cipherAndTag = finished.outData ?? new Uint8Array(0);
  const out = new Uint8Array(12 + cipherAndTag.length);
  out.set(nonce, 0);
  out.set(cipherAndTag, 12);
  return out;
}

export async function huksUnwrapSecret(sealed: Uint8Array): Promise<Uint8Array> {
  if (sealed.length <= 28) {
    throw new Error('corrupted sealed secret');
  }
  await ensureAesWrapKey();
  const nonce = sealed.slice(0, 12);
  const ctOnly = sealed.slice(12, sealed.length - 16);
  const aeadTag = sealed.slice(sealed.length - 16);
  const props: Array<huks.HuksParam> = [
    makeParam(huks.HuksTag.HUKS_TAG_ALGORITHM, huks.HuksKeyAlg.HUKS_ALG_AES),
    makeParam(huks.HuksTag.HUKS_TAG_KEY_SIZE, huks.HuksKeySize.HUKS_AES_KEY_SIZE_256),
    makeParam(huks.HuksTag.HUKS_TAG_PURPOSE, huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_DECRYPT),
    makeParam(huks.HuksTag.HUKS_TAG_BLOCK_MODE, huks.HuksCipherMode.HUKS_MODE_GCM),
    makeParam(huks.HuksTag.HUKS_TAG_PADDING, huks.HuksKeyPadding.HUKS_PADDING_NONE),
    makeParam(huks.HuksTag.HUKS_TAG_NONCE, nonce),
    makeParam(huks.HuksTag.HUKS_TAG_ASSOCIATED_DATA, AAD_BYTES),
    makeParam(huks.HuksTag.HUKS_TAG_AE_TAG, aeadTag),
  ];
  const session = await huks.initSession(FILE_KEY_ALIAS, { properties: props });
  const finished = await huks.finishSession(session.handle, { properties: props, inData: ctOnly });
  if (!finished.outData) {
    throw new Error('HUKS unwrap returned empty data');
  }
  return new Uint8Array(finished.outData);
}

export function readBinaryFile(path: string): Uint8Array | null {
  try {
    if (!fileIo.accessSync(path)) {
      return null;
    }
    const stat = fileIo.statSync(path);
    if (stat.size <= 0) {
      return null;
    }
    const f = fileIo.openSync(path, fileIo.OpenMode.READ_ONLY);
    try {
      const ab = new ArrayBuffer(stat.size);
      fileIo.readSync(f.fd, ab);
      return new Uint8Array(ab);
    } finally {
      fileIo.closeSync(f);
    }
  } catch {
    return null;
  }
}

export function writeBinaryFileAtomic(path: string, data: Uint8Array): void {
  const tmp = `${path}.tmp`;
  const f = fileIo.openSync(tmp, fileIo.OpenMode.CREATE | fileIo.OpenMode.TRUNC | fileIo.OpenMode.WRITE_ONLY);
  try {
    fileIo.writeSync(f.fd, data.buffer.slice(data.byteOffset, data.byteOffset + data.byteLength));
    fileIo.fsyncSync(f.fd);
  } finally {
    fileIo.closeSync(f);
  }
  fileIo.renameSync(tmp, path);
}

/** Unwraps or creates the 32-byte EL2 SQLite/state master key. Caller MUST wipe returned bytes after coreSetFileKey. */
export async function ensureMasterFileKey(el2FilesDir: string): Promise<Uint8Array> {
  huksStorageDir = el2FilesDir;
  loadRootKeyIndex();
  const path = `${el2FilesDir}/file-key.bin`;
  const existing = readBinaryFile(path);
  if (existing !== null) {
    return huksUnwrapSecret(existing);
  }
  const fresh = randomBytes(32);
  const wrapped = await huksWrapSecret(fresh);
  writeBinaryFileAtomic(path, wrapped);
  return fresh;
}

function rootKeyIndexPath(): string {
  return huksStorageDir.length > 0 ? `${huksStorageDir}/root-keys.json` : '';
}

function loadRootKeyIndex(): void {
  const idxPath = rootKeyIndexPath();
  if (idxPath.length === 0) return;
  const raw = readBinaryFile(idxPath);
  if (raw === null || raw.byteLength === 0) return;
  try {
    const dec = new util.TextDecoder('utf-8');
    const parsed = JSON.parse(dec.decodeToString(raw)) as Record<string, string>;
    const keys = Object.keys(parsed);
    for (let i = 0; i < keys.length; i++) {
      const k = keys[i];
      const v = parsed[k];
      if (k.length > 0 && typeof v === 'string' && v.length > 0) {
        rootKeyAliasCache.set(k, v);
      }
    }
  } catch {
    // Ignore corrupted index
  }
}

function saveRootKeyIndex(): void {
  const idxPath = rootKeyIndexPath();
  if (idxPath.length === 0) return;
  const obj: Record<string, string> = {};
  rootKeyAliasCache.forEach((alias: string, kid: string) => {
    obj[kid] = alias;
  });
  const enc = new util.TextEncoder();
  writeBinaryFileAtomic(idxPath, enc.encodeInto(JSON.stringify(obj)));
}

export function isDeviceScreenLockEnrolled(): boolean {
  try {
    userAuth.getAvailableStatus(userAuth.UserAuthType.PIN, userAuth.AuthTrustLevel.ATL2);
    return true;
  } catch {
    return false;
  }
}

function promptUserIamToken(challenge: Uint8Array, title: string): Promise<Uint8Array> {
  return new Promise<Uint8Array>((resolve, reject) => {
    try {
      const authTypes: Array<userAuth.UserAuthType> = [userAuth.UserAuthType.PIN];
      try {
        userAuth.getAvailableStatus(userAuth.UserAuthType.FINGERPRINT, userAuth.AuthTrustLevel.ATL2);
        authTypes.push(userAuth.UserAuthType.FINGERPRINT);
      } catch {
        // Fingerprint not enrolled on this device
      }
      try {
        userAuth.getAvailableStatus(userAuth.UserAuthType.FACE, userAuth.AuthTrustLevel.ATL2);
        authTypes.push(userAuth.UserAuthType.FACE);
      } catch {
        // Face not enrolled on this device
      }
      const authParam: userAuth.AuthParam = {
        challenge: challenge,
        authType: authTypes,
        authTrustLevel: userAuth.AuthTrustLevel.ATL2,
      };
      const widgetParam: userAuth.WidgetParam = {
        title: title,
      };
      const instance = userAuth.getUserAuthInstance(authParam, widgetParam);
      instance.on('result', {
        onResult(result: userAuth.UserAuthResult): void {
          instance.off('result');
          if (result.result === userAuth.UserAuthResultCode.SUCCESS && result.token) {
            resolve(new Uint8Array(result.token));
          } else {
            reject(new Error(`authentication failed (${result.result})`));
          }
        },
      });
      instance.start();
    } catch (err) {
      reject(err instanceof Error ? err : new Error(String(err)));
    }
  });
}

function rootAliasFor(useUnenrolledE2eKey: boolean, rootKeyId?: string): string {
  const clean = (rootKeyId ?? '').replace(/[^A-Za-z0-9._-]/g, '');
  if (useUnenrolledE2eKey) {
    return clean.length > 0 ? `${TEST_ROOT_KEY_ALIAS}.${clean}` : TEST_ROOT_KEY_ALIAS;
  }
  return clean.length > 0 ? `hermesh.root.${clean}` : ROOT_KEY_ALIAS;
}

export async function confirmLocalDeviceOwner(
  promptTitle: string,
  allowAutomatedE2eWithoutPin: boolean = false
): Promise<boolean> {
  const enrolled = isDeviceScreenLockEnrolled();
  if (!enrolled) {
    if (allowAutomatedE2eWithoutPin) {
      return true;
    }
    throw new Error('DEVICE_LOCK_REQUIRED');
  }
  const token = await promptUserIamToken(randomBytes(32), promptTitle);
  wipeBytes(token);
  return true;
}

export async function deleteSpecificRootHuksKey(rootKeyId?: string): Promise<void> {
  loadRootKeyIndex();
  const emptyOpts: huks.HuksOptions = { properties: [] };
  const aliases: Array<string> = [rootAliasFor(false, rootKeyId), rootAliasFor(true, rootKeyId)];
  if (rootKeyId !== undefined && rootKeyId.length > 0) {
    const mapped = rootKeyAliasCache.get(rootKeyId);
    if (mapped !== undefined && mapped.length > 0) {
      aliases.unshift(mapped);
    }
    rootKeyAliasCache.delete(rootKeyId);
    saveRootKeyIndex();
  }
  for (let i = 0; i < aliases.length; i++) {
    try {
      await huks.deleteKeyItem(aliases[i], emptyOpts);
    } catch {
      // Ignore if key was never generated
    }
  }
}

function buildRootKeyGenProps(useUnenrolledE2eKey: boolean): Array<huks.HuksParam> {
  const baseProps: Array<huks.HuksParam> = [
    makeParam(huks.HuksTag.HUKS_TAG_ALGORITHM, huks.HuksKeyAlg.HUKS_ALG_ECC),
    makeParam(huks.HuksTag.HUKS_TAG_KEY_SIZE, huks.HuksKeySize.HUKS_ECC_KEY_SIZE_256),
    makeParam(
      huks.HuksTag.HUKS_TAG_PURPOSE,
      huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_SIGN | huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_VERIFY
    ),
    makeParam(huks.HuksTag.HUKS_TAG_DIGEST, huks.HuksKeyDigest.HUKS_DIGEST_SHA256),
  ];
  if (!useUnenrolledE2eKey) {
    baseProps.push(
      makeParam(
        huks.HuksTag.HUKS_TAG_USER_AUTH_TYPE,
        huks.HuksUserAuthType.HUKS_USER_AUTH_TYPE_PIN |
          huks.HuksUserAuthType.HUKS_USER_AUTH_TYPE_FINGERPRINT |
          huks.HuksUserAuthType.HUKS_USER_AUTH_TYPE_FACE
      ),
      makeParam(
        huks.HuksTag.HUKS_TAG_KEY_AUTH_ACCESS_TYPE,
        huks.HuksAuthAccessType.HUKS_AUTH_ACCESS_INVALID_CLEAR_PASSWORD
      ),
      makeParam(huks.HuksTag.HUKS_TAG_CHALLENGE_TYPE, huks.HuksChallengeType.HUKS_CHALLENGE_TYPE_NORMAL),
      makeParam(huks.HuksTag.HUKS_TAG_AUTH_TIMEOUT, 10)
    );
  }
  return baseProps;
}

interface ResolvedRootKey {
  alias: string;
  spkiDer: Uint8Array;
}

async function createFreshRootEcdsaKey(useUnenrolledE2eKey: boolean): Promise<ResolvedRootKey> {
  loadRootKeyIndex();
  const suffix = bytesToHex(randomBytes(8));
  const alias = useUnenrolledE2eKey ? `hermesh.root.e2e.${suffix}` : `hermesh.root.${suffix}`;
  const opts: huks.HuksOptions = { properties: buildRootKeyGenProps(useUnenrolledE2eKey) };
  await huks.generateKeyItem(alias, opts);
  const exported = await huks.exportKeyItem(alias, { properties: [] });
  if (!exported.outData) {
    throw new Error('failed to export HUKS P-256 public key');
  }
  const spkiDer = new Uint8Array(exported.outData);
  const kid = keyId(spkiDer);
  rootKeyAliasCache.set(kid, alias);
  saveRootKeyIndex();
  const res: ResolvedRootKey = { alias: alias, spkiDer: spkiDer };
  return res;
}

async function resolveExistingRootEcdsaKey(
  useUnenrolledE2eKey: boolean,
  requestedKeyId?: string
): Promise<ResolvedRootKey> {
  loadRootKeyIndex();
  const targetKid = (requestedKeyId ?? '').trim();
  const candidates: Array<string> = [];
  if (targetKid.length > 0) {
    const mapped = rootKeyAliasCache.get(targetKid);
    if (mapped !== undefined && mapped.length > 0) {
      candidates.push(mapped);
    }
    candidates.push(rootAliasFor(useUnenrolledE2eKey, targetKid));
  }
  rootKeyAliasCache.forEach((alias: string) => {
    if (!candidates.includes(alias)) {
      candidates.push(alias);
    }
  });
  candidates.push(ROOT_KEY_ALIAS);
  candidates.push(TEST_ROOT_KEY_ALIAS);

  for (let i = 0; i < candidates.length; i++) {
    const alias = candidates[i];
    try {
      const exists = await huks.isKeyItemExist(alias, { properties: [] });
      if (!exists) continue;
      const exported = await huks.exportKeyItem(alias, { properties: [] });
      if (!exported.outData) continue;
      const spkiDer = new Uint8Array(exported.outData);
      const actualKid = keyId(spkiDer);
      if (targetKid.length === 0 || actualKid === targetKid) {
        rootKeyAliasCache.set(actualKid, alias);
        saveRootKeyIndex();
        const res: ResolvedRootKey = { alias: alias, spkiDer: spkiDer };
        return res;
      }
    } catch {
      // Try next candidate alias
    }
  }

  throw new Error(L('This iPhone does not have that owner key'));
}

export async function signBatchWithHuks(
  items: Array<SigningPayloadItem>,
  promptTitle: string,
  allowAutomatedE2eWithoutPin: boolean = false
): Promise<Array<SignedEntryInput>> {
  const enrolled = isDeviceScreenLockEnrolled();
  const useE2eKey = !enrolled && allowAutomatedE2eWithoutPin;
  if (!enrolled && !useE2eKey) {
    throw new Error('DEVICE_LOCK_REQUIRED');
  }

  const results: Array<SignedEntryInput> = [];

  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    if (item.deleteRootKey === true) {
      await deleteSpecificRootHuksKey(item.rootKeyId);
      results.push({
        id: item.id,
        signature: new Uint8Array(0),
        publicKey: new Uint8Array(0),
      });
      continue;
    }

    if (item.createRootKey) {
      const created = await createFreshRootEcdsaKey(useE2eKey);
      results.push({
        id: item.id,
        signature: new Uint8Array(0),
        publicKey: created.spkiDer,
      });
      continue;
    }

    const resolved = await resolveExistingRootEcdsaKey(useE2eKey, item.rootKeyId);
    const alias = resolved.alias;
    const spkiDer = resolved.spkiDer;

    const signProps: Array<huks.HuksParam> = [
      makeParam(huks.HuksTag.HUKS_TAG_ALGORITHM, huks.HuksKeyAlg.HUKS_ALG_ECC),
      makeParam(huks.HuksTag.HUKS_TAG_KEY_SIZE, huks.HuksKeySize.HUKS_ECC_KEY_SIZE_256),
      makeParam(huks.HuksTag.HUKS_TAG_PURPOSE, huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_SIGN),
      makeParam(huks.HuksTag.HUKS_TAG_DIGEST, huks.HuksKeyDigest.HUKS_DIGEST_SHA256),
    ];
    const initOpts: huks.HuksOptions = { properties: signProps };
    const session = await huks.initSession(alias, initOpts);

    const finishProps: Array<huks.HuksParam> = [
      makeParam(huks.HuksTag.HUKS_TAG_ALGORITHM, huks.HuksKeyAlg.HUKS_ALG_ECC),
      makeParam(huks.HuksTag.HUKS_TAG_KEY_SIZE, huks.HuksKeySize.HUKS_ECC_KEY_SIZE_256),
      makeParam(huks.HuksTag.HUKS_TAG_PURPOSE, huks.HuksKeyPurpose.HUKS_KEY_PURPOSE_SIGN),
      makeParam(huks.HuksTag.HUKS_TAG_DIGEST, huks.HuksKeyDigest.HUKS_DIGEST_SHA256),
    ];
    if (!useE2eKey) {
      const challenge = session.challenge ?? randomBytes(32);
      const authToken = await promptUserIamToken(challenge, promptTitle);
      finishProps.push(makeParam(huks.HuksTag.HUKS_TAG_AUTH_TOKEN, authToken));
    }

    const finishOpts: huks.HuksOptions = {
      properties: finishProps,
      inData: item.message,
    };
    const finished = await huks.finishSession(session.handle, finishOpts);
    if (!finished.outData) {
      throw new Error('HUKS ECDSA signature empty');
    }
    results.push({
      id: item.id,
      signature: new Uint8Array(finished.outData),
      publicKey: spkiDer,
    });
  }
  return results;
}

export async function deleteAllHuksKeys(el2FilesDir: string): Promise<void> {
  huksStorageDir = el2FilesDir;
  loadRootKeyIndex();
  const emptyOpts: huks.HuksOptions = { properties: [] };
  const aliases: Array<string> = [ROOT_KEY_ALIAS, TEST_ROOT_KEY_ALIAS, FILE_KEY_ALIAS];
  rootKeyAliasCache.forEach((alias: string) => {
    if (!aliases.includes(alias)) {
      aliases.push(alias);
    }
  });
  rootKeyAliasCache.clear();
  for (let i = 0; i < aliases.length; i++) {
    try {
      await huks.deleteKeyItem(aliases[i], emptyOpts);
    } catch {
      // Ignore if key was not created yet
    }
  }
  const files: Array<string> = [
    `${el2FilesDir}/file-key.bin`,
    `${el2FilesDir}/notice-key.bin`,
    `${el2FilesDir}/root-keys.json`,
    `${el2FilesDir}/world.json`,
  ];
  for (let i = 0; i < files.length; i++) {
    try {
      if (fileIo.accessSync(files[i])) {
        fileIo.unlinkSync(files[i]);
      }
    } catch {
      // Ignore missing files
    }
  }
  wipeBytes(new Uint8Array(1));
}
