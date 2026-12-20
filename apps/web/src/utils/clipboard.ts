/** 复制文本到剪贴板并返回是否成功；navigator.clipboard 仅安全上下文可用，需选区路径兜底。 */
export async function copyText(text: string): Promise<boolean> {
  if (navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      // 权限或策略拒绝时退回选区路径；仍失败交给调用方。
    }
  }
  return copyViaSelection(text)
}

/** 选区 + execCommand 复制，任何上下文可用；须用户手势触发。 */
function copyViaSelection(text: string): boolean {
  const textarea = document.createElement('textarea')
  textarea.value = text
  textarea.setAttribute('readonly', '')
  // 不能 display:none，否则元素选不中导致复制静默失败。
  textarea.style.position = 'fixed'
  textarea.style.top = '0'
  textarea.style.left = '-9999px'
  document.body.appendChild(textarea)

  const selection = document.getSelection()
  // 记住并恢复用户原选区。
  const previous = selection && selection.rangeCount > 0 ? selection.getRangeAt(0) : null

  let copied = false
  try {
    textarea.select()
    copied = document.execCommand('copy')
  } catch {
    copied = false
  } finally {
    document.body.removeChild(textarea)
    if (selection && previous) {
      selection.removeAllRanges()
      selection.addRange(previous)
    }
  }
  return copied
}
