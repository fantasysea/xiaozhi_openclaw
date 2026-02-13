/**
 * index.ts — 小智 ESP32 OpenClaw Channel 插件入口
 *
 * OpenClaw 通过 jiti 加载此文件，调用 register() 注册 channel 插件。
 */

import type { ChannelPlugin, OpenClawPluginApi } from "openclaw/plugin-sdk";
import { emptyPluginConfigSchema } from "openclaw/plugin-sdk";
import { xiaozhiPlugin } from "./src/channel.js";
import { setRuntime } from "./src/bridge.js";

let _api: OpenClawPluginApi | null = null;

export function getApi(): OpenClawPluginApi {
  if (!_api) throw new Error("xiaozhi plugin not initialized");
  return _api;
}

const plugin = {
  id: "xiaozhi",
  name: "小智语音助手",
  description:
    "ESP32 小智设备 Channel 插件 — 通过 WebSocket Bridge 桥接 Go 服务器，利用 OpenClaw STT/LLM/TTS 全流程处理语音。",
  configSchema: emptyPluginConfigSchema(),

  register(api: OpenClawPluginApi) {
    _api = api;

    // 保存运行时引用，供 bridge 调用 OpenClaw 核心 API
    setRuntime(api.runtime, api.config);

    // 注册 Channel 插件
    api.registerChannel({ plugin: xiaozhiPlugin as ChannelPlugin });

    console.log("[xiaozhi] Channel 插件已注册");
  },
};

export default plugin;
