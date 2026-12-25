/**
 * 图片输入：把用户选择的文件压成 data URL（移植自 dojo `imageInput.ts`，阈值对齐
 * majortom TUI 的 5MB/张上限，见 tui/images.go）。
 *
 * 为什么在浏览器里压而不是直接塞原图：
 * - 原图动辄 10MB+，base64 后更大，会把 WS 帧和模型请求一起撑大；
 * - 服务端/TUI 的上限是 5MB/张，超限会被拒绝。
 *
 * 策略：长边 ≤ 1568px（主流视觉模型的有效分辨率），JPEG 质量从 0.86
 * 逐档降到 0.5，直到 data URL 落进 4.5MB 以内（留出 base64 之外字段的余量）。
 */

import { t } from './i18n'

/** 单条消息最多几张图。 */
export const MAX_IMAGES_PER_MESSAGE = 4

const MAX_DIMENSION = 1568
const MAX_DATA_URL_BYTES = 4_500_000
const MIN_QUALITY = 0.5
/** 原图超过这个体积直接拒绝，避免在 canvas 解码时卡死内存。 */
const MAX_SOURCE_BYTES = 25 << 20

export async function compressImageFile(file: File): Promise<string> {
  if (!file.type.startsWith('image/')) {
    throw new Error(t('仅支持图片文件'))
  }
  if (file.size > MAX_SOURCE_BYTES) {
    throw new Error(t('图片太大了（超过 25MB），请先压缩'))
  }

  const bitmap = await createImageBitmap(file)
  try {
    const scale = Math.min(1, MAX_DIMENSION / Math.max(bitmap.width, bitmap.height))
    const width = Math.max(1, Math.round(bitmap.width * scale))
    const height = Math.max(1, Math.round(bitmap.height * scale))

    const canvas = document.createElement('canvas')
    canvas.width = width
    canvas.height = height
    const ctx = canvas.getContext('2d')
    if (!ctx) throw new Error(t('浏览器不支持图片处理'))
    // JPEG 没有透明通道；不铺白底的话透明区域会变黑。
    ctx.fillStyle = '#fff'
    ctx.fillRect(0, 0, width, height)
    ctx.drawImage(bitmap, 0, 0, width, height)

    let quality = 0.86
    let data = canvas.toDataURL('image/jpeg', quality)
    while (data.length > MAX_DATA_URL_BYTES && quality > MIN_QUALITY) {
      quality = Math.max(MIN_QUALITY, quality - 0.12)
      data = canvas.toDataURL('image/jpeg', quality)
    }
    if (data.length > MAX_DATA_URL_BYTES) {
      throw new Error(t('图片太大，压缩后仍超过上限，请换一张'))
    }
    return data
  } finally {
    bitmap.close()
  }
}

/** 去掉 data URL 前缀，只留 base64 载荷（majortom Attachment 的 `data` 字段）。 */
export function splitDataUrl(dataUrl: string, fallbackMime: string): { mime_type: string; data: string } {
  const idx = dataUrl.indexOf(',')
  if (idx < 0) return { mime_type: fallbackMime, data: dataUrl }
  const header = dataUrl.slice(0, idx)
  const mime = /^data:([^;]+)/.exec(header)?.[1] || fallbackMime
  return { mime_type: mime, data: dataUrl.slice(idx + 1) }
}
