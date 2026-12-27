// Huawei Push Kit token registration, HUKS-sealed X25519 Notice keypair management,
// @kit.CryptoArchitectureKit NoticeCryptoProvider implementation (RFC 9180 HPKE),
// @kit.NotificationKit slot & retraction management, and @kit.BackgroundTasksKit suspend delay.

import { common, Want, wantAgent } from '@kit.AbilityKit';
import { backgroundTaskManager } from '@kit.BackgroundTasksKit';
import { cryptoFramework } from '@kit.CryptoArchitectureKit';
import { notificationManager } from '@kit.NotificationKit';
import { pushService } from '@kit.PushKit';
import { FormattedNoticeContent, HermeshEngine, NoticeCryptoProvider } from '../gen/hermesh_sdk';
import {
  huksUnwrapSecret,
  huksWrapSecret,
  readBinaryFile,
  writeBinaryFileAtomic,
} from '../security/HuksSigner';

// RFC 8410 ASN.1 DER prefixes for X25519 32-byte raw keys
const X25519_PKCS8_PREFIX: Uint8Array = new Uint8Array([
  0x30, 0x2e, 0x02, 0x01, 0x00, 0x30, 0x05, 0x06,
  0x03, 0x2b, 0x65, 0x6e, 0x04, 0x22, 0x04, 0x20,
]);
const X25519_SPKI_PREFIX: Uint8Array = new Uint8Array([
  0x30, 0x2a, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65,
  0x6e, 0x03, 0x21, 0x00,
]);

function concatTwo(a: Uint8Array, b: Uint8Array): Uint8Array {
  const out = new Uint8Array(a.length + b.length);
  out.set(a, 0);
  out.set(b, a.length);
  return out;
}

export class HarmonyNoticeCrypto implements NoticeCryptoProvider {
  async x25519PublicFromPrivate(priv32: Uint8Array): Promise<Uint8Array> {
    // Stored notice-key.bin holds [priv32 || pub32] (64 bytes) when loaded via loadNoticePrivateAndPublic,
    // or if given 32-byte priv key we derive pub via AsyKeyGenerator convertKey / saved pair.
    if (priv32.length === 64) {
      return priv32.slice(32, 64);
    }
    const gen = cryptoFramework.createAsyKeyGenerator('X25519');
    const pkcs8 = concatTwo(X25519_PKCS8_PREFIX, priv32);
    const pair = await gen.convertKey(null, { data: pkcs8 });
    const spki = pair.pubKey.getEncoded();
    return new Uint8Array(spki.data.slice(spki.data.length - 32));
  }

  async x25519Dh(priv32: Uint8Array, peerPub32: Uint8Array): Promise<Uint8Array> {
    const rawPriv = priv32.length === 64 ? priv32.slice(0, 32) : priv32;
    const gen = cryptoFramework.createAsyKeyGenerator('X25519');
    const pkcs8 = concatTwo(X25519_PKCS8_PREFIX, rawPriv);
    const spki = concatTwo(X25519_SPKI_PREFIX, peerPub32);
    const privPair = await gen.convertKey(null, { data: pkcs8 });
    const pubPair = await gen.convertKey({ data: spki }, null);
    const ka = cryptoFramework.createKeyAgreement('X25519');
    const secret = await ka.generateSecret(privPair.priKey, pubPair.pubKey);
    return new Uint8Array(secret.data);
  }

  async aes128GcmOpen(key16: Uint8Array, nonce12: Uint8Array, ciphertextAndTag: Uint8Array): Promise<Uint8Array> {
    if (ciphertextAndTag.length < 16) {
      throw new Error('ciphertext shorter than GCM tag');
    }
    const ct = ciphertextAndTag.slice(0, ciphertextAndTag.length - 16);
    const tag = ciphertextAndTag.slice(ciphertextAndTag.length - 16);
    const symGen = cryptoFramework.createSymKeyGenerator('AES128');
    const symKey = await symGen.convertKey({ data: key16 });
    const gcmParams: cryptoFramework.GcmParamsSpec = {
      iv: { data: nonce12 },
      aad: { data: new Uint8Array(0) },
      authTag: { data: tag },
      algName: 'GcmParamsSpec',
    };
    const cipher = cryptoFramework.createCipher('AES128|GCM|NoPadding');
    await cipher.init(cryptoFramework.CryptoMode.DECRYPT_MODE, symKey, gcmParams);
    const plainBlob = await cipher.doFinal({ data: ct });
    return new Uint8Array(plainBlob.data);
  }
}

export interface NoticeKeyBundle {
  priv32: Uint8Array;
  pub32: Uint8Array;
}

export async function ensureNoticeKeyPair(el2FilesDir: string): Promise<NoticeKeyBundle> {
  const path = `${el2FilesDir}/notice-key.bin`;
  const existing = readBinaryFile(path);
  if (existing !== null) {
    const raw64 = await huksUnwrapSecret(existing);
    if (raw64.length === 64) {
      return {
        priv32: raw64.slice(0, 32),
        pub32: raw64.slice(32, 64),
      };
    }
  }
  const gen = cryptoFramework.createAsyKeyGenerator('X25519');
  const pair = await gen.generateKeyPair();
  const priDer = pair.priKey.getEncoded().data;
  const pubDer = pair.pubKey.getEncoded().data;
  const priv32 = new Uint8Array(priDer.slice(priDer.length - 32));
  const pub32 = new Uint8Array(pubDer.slice(pubDer.length - 32));
  const combined = concatTwo(priv32, pub32);
  const wrapped = await huksWrapSecret(combined);
  writeBinaryFileAtomic(path, wrapped);
  return { priv32, pub32 };
}

/** Cache minimal public+private HPKE notice decryption helper for RemoteNotificationExtAbility. */
export async function loadNoticeKeyForExtension(el2FilesDir: string): Promise<NoticeKeyBundle | null> {
  const path = `${el2FilesDir}/notice-key.bin`;
  const existing = readBinaryFile(path);
  if (existing === null) {
    return null;
  }
  const raw64 = await huksUnwrapSecret(existing);
  if (raw64.length !== 64) {
    return null;
  }
  return {
    priv32: raw64.slice(0, 32),
    pub32: raw64.slice(32, 64),
  };
}

export async function setupNotificationSlotsAndPush(
  ctx: common.UIAbilityContext,
  el2FilesDir: string,
  engine: HermeshEngine
): Promise<void> {
  try {
    await notificationManager.addSlot(notificationManager.SlotType.SOCIAL_COMMUNICATION);
    await notificationManager.addSlot(notificationManager.SlotType.SERVICE_INFORMATION);
  } catch {
    // Slot setup is best-effort
  }

  try {
    await notificationManager.requestEnableNotification(ctx);
  } catch {
    // Non-fatal on headless emulator or if already answered
  }

  if (engine.isDemo) {
    return;
  }

  try {
    const keys = await ensureNoticeKeyPair(el2FilesDir);
    const token = await pushService.getToken();
    if (token && token.length > 0) {
      await engine.registerHuaweiPush(token, keys.pub32, false);
    }
  } catch {
    // Huawei Push service unavailable on unsigned / emulator images without HMS login
  }
}

function hashTagToNotificationId(tag: string): number {
  let h = 2166136261;
  for (let i = 0; i < tag.length; i++) {
    h ^= tag.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return (h >>> 0) % 100000000;
}

async function createEntryWantAgent(
  bundleName: string,
  params: Record<string, Object>,
  reqCode: number
): Promise<Object> {
  const w: Want = {
    bundleName: bundleName,
    abilityName: 'EntryAbility',
    parameters: params,
  };
  const info: wantAgent.WantAgentInfo = {
    wants: [w],
    actionType: wantAgent.OperationType.START_ABILITY,
    requestCode: reqCode,
    actionFlags: [wantAgent.WantAgentFlags.UPDATE_PRESENT_FLAG],
  };
  return await wantAgent.getWantAgent(info);
}

export async function publishNoticeNotification(
  bundleName: string,
  notice: FormattedNoticeContent
): Promise<void> {
  if (notice.silent) {
    if (notice.threadId.length > 0) {
      await retractNoticeNotification(notice.threadId);
    }
    return;
  }
  const tag = notice.threadId.length > 0 ? notice.threadId : `notice-${Date.now()}`;
  const id = hashTagToNotificationId(tag);
  const sessionParam = notice.info['session'] ?? '';
  const machineParam = notice.info['her'] ?? notice.info['machine'] ?? '';
  const pairingParam = notice.info['pairing'] ?? '';
  const questionParam = notice.info['question'] ?? '';
  const itemParam = notice.info['item'] ?? '';

  const baseParams: Record<string, Object> = {};
  baseParams['hermesh_session'] = sessionParam;
  baseParams['hermesh_machine'] = machineParam;
  baseParams['hermesh_pairing'] = pairingParam;
  const tapAgent = await createEntryWantAgent(bundleName, baseParams, id);

  const buttons: Array<notificationManager.NotificationActionButton> = [];
  const maxOpts = Math.min(3, notice.options.length);
  for (let i = 0; i < maxOpts; i++) {
    const optLabel = notice.options[i];
    if (optLabel.length === 0) continue;
    const optParams: Record<string, Object> = {};
    optParams['hermesh_session'] = sessionParam;
    optParams['hermesh_machine'] = machineParam;
    optParams['hermesh_question'] = questionParam;
    optParams['hermesh_item'] = itemParam;
    optParams['hermesh_answer'] = optLabel;
    const optAgent = await createEntryWantAgent(bundleName, optParams, id + i + 1);
    buttons.push({
      title: optLabel,
      wantAgent: optAgent,
    });
  }

  const req: notificationManager.NotificationRequest = {
    id: id,
    notificationSlotType: notificationManager.SlotType.SOCIAL_COMMUNICATION,
    groupName: tag,
    wantAgent: tapAgent,
    actionButtons: buttons.length > 0 ? buttons : undefined,
    content: {
      notificationContentType: notificationManager.ContentType.NOTIFICATION_CONTENT_BASIC_TEXT,
      normal: {
        title: notice.title.length > 0 ? notice.title : 'Hermesh',
        text: notice.body.length > 0 ? notice.body : notice.subtitle,
        additionalText: notice.subtitle,
      },
    },
  };
  try {
    await notificationManager.publish(req);
  } catch {
    // Notification permission may be disabled by user
  }
}

export async function retractNoticeNotification(tag: string): Promise<void> {
  if (tag.length === 0) return;
  try {
    await notificationManager.cancel(hashTagToNotificationId(tag));
  } catch {
    // Ignore if already dismissed
  }
}

export async function runWithTransientBackgroundTask<T>(reason: string, task: () => Promise<T>): Promise<T> {
  let requestId: number = -1;
  try {
    const delayInfo = backgroundTaskManager.requestSuspendDelay(reason, () => {
      if (requestId >= 0) {
        try {
          backgroundTaskManager.cancelSuspendDelay(requestId);
        } catch {
          // Already expired
        }
        requestId = -1;
      }
    });
    requestId = delayInfo.requestId;
  } catch {
    requestId = -1;
  }
  try {
    return await task();
  } finally {
    if (requestId >= 0) {
      try {
        backgroundTaskManager.cancelSuspendDelay(requestId);
      } catch {
        // Ignore cleanup failure
      }
    }
  }
}
