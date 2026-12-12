/**
 * 页面脚本启动时立刻装配 window.api 与系统文件拖放路由。
 *
 * 必须作为 main.tsx 的第一个 import：部分模块（如 transferStore）在模块作用域
 * 就会调用 window.api，晚于它们的赋值会导致启动即报错。
 */
import { createMyGoApi } from './apiBridge'
import { installExternalDrop } from './externalDrop'

window.api = createMyGoApi()
installExternalDrop()