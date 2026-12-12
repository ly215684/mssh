/**
 * 从系统拖入窗口的文件：DOM 的 drop 事件拿不到真实路径，MyGo 通过 onFileDrop
 * 把路径与落点坐标交给页面，这里按落点元素上的 data-pane 路由到对应面板。
 */
import { isMyGo, onFileDrop } from 'mygo-runtime'

/** 面板的文件拖放处理函数。 */
type DropHandler = (paths: string[]) => void

/** 各面板的拖放处理函数（key 为 data-pane 的值）。 */
const handlers = new Map<string, DropHandler>()

let installed = false

/** 在全应用安装一次系统文件拖放路由（页面脚本启动时调用）。 */
export function installExternalDrop(): void {
  if (installed || !isMyGo()) return
  installed = true
  onFileDrop(({ paths, x, y }) => {
    if (!paths.length) return
    const target = document.elementFromPoint(x, y)?.closest('[data-pane]')
    const pane = target?.getAttribute('data-pane')
    if (!pane) return
    handlers.get(pane)?.(paths)
  })
}

/** 为某个面板注册系统文件拖放处理，返回注销函数。 */
export function registerExternalDrop(pane: string, handler: DropHandler): () => void {
  handlers.set(pane, handler)
  return () => {
    if (handlers.get(pane) === handler) handlers.delete(pane)
  }
}