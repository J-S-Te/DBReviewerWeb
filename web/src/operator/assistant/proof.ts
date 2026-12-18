/**
 * 用途 在本机解码并按比例缩小证明图，去除拍摄定位等元数据，不上传原始文件。
 * 参数 file 为用户选中的一张 PNG 或 JPEG。
 * 返回值 仅供草稿与导出使用的图片数据地址，超限或无法解码时抛出错误。
 */
export async function prepareProof(file: File) {
  if (!['image/jpeg', 'image/png'].includes(file.type) || file.size > 10 * 1024 * 1024) {
    throw new Error('请上传 10 MiB 以内的 PNG 或 JPEG 图片')
  }
  const image = await createImageBitmap(file)
  try {
    const canvas = document.createElement('canvas')
    const ctx = canvas.getContext('2d')
    if (!ctx) throw new Error('当前浏览器无法处理证明图片')
    for (const edge of [2200, 1800, 1400, 1100]) {
      const scale = Math.min(1, edge / Math.max(image.width, image.height))
      canvas.width = Math.max(1, Math.round(image.width * scale))
      canvas.height = Math.max(1, Math.round(image.height * scale))
      ctx.fillStyle = '#fff'
      ctx.fillRect(0, 0, canvas.width, canvas.height)
      ctx.drawImage(image, 0, 0, canvas.width, canvas.height)
      const value = canvas.toDataURL('image/jpeg', 0.9)
      if (value.startsWith('data:image/jpeg;base64,') && value.length <= 1300000) return value
    }
    throw new Error('图片过大，请裁去多余背景后重试')
  } finally {
    image.close()
  }
}
