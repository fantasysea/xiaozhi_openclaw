/**
 * channel.ts — 小智 ESP32 Channel 插件定义
 *
 * 参考 clawdbot-feishu 插件结构，为 OpenClaw 注册一个名为 "xiaozhi" 的 Channel。
 * 通过 WebSocket Bridge 桥接 Go 服务器，实现：
 *   ESP32 Opus 音频 → Go 服务器 → Bridge → OpenClaw STT/LLM/TTS → Bridge → Go 服务器 → ESP32
 */

import type {
  ChannelPlugin,
  ChannelMeta,
  ChannelCapabilities,
  ChannelOutboundAdapter,
  OpenClawConfig,
} from "openclaw/plugin-sdk";
import { startBridgeServer, getBridgeServer } from "./bridge.js";

// ======================== Channel 元数据 ========================

const meta: ChannelMeta = {
  id: "xiaozhi",
  label: "小智语音助手",
  selectionLabel: "小智 ESP32 语音设备",
  docsPath: "xiaozhi",
  blurb: "ESP32 小智设备语音通道，通过 WebSocket Bridge 桥接 Go 服务器。",
};

// ======================== Channel 能力 ========================

const capabilities: ChannelCapabilities = {
  chatTypes: ["direct"],
  media: true,     // 支持音频媒体
  threads: false,
  polls: false,
  reactions: false,
  edit: false,
  reply: false,
};

// ======================== 账户配置 ========================

type XiaozhiAccount = {
  id: string;
  enabled: boolean;
  port: number;
};

// ======================== Outbound 适配器 ========================

const xiaozhiOutbound: ChannelOutboundAdapter = {
  deliveryMode: "direct",

  // 发送文本回复
  sendText: async (ctx) => {
    const bridge = getBridgeServer();
    if (!bridge) return { ok: false, error: new Error("bridge not running") };

    const sessionId = ctx.to.replace(/^xiaozhi:/, "");
    bridge.sendToSession(sessionId, {
      type: "reply_text",
      session_id: sessionId,
      text: ctx.text,
    });
    return { ok: true };
  },

  // 发送媒体回复（TTS 音频文件路径）
  sendMedia: async (ctx) => {
    const bridge = getBridgeServer();
    if (!bridge) return { ok: false, error: new Error("bridge not running") };

    const sessionId = ctx.to.replace(/^xiaozhi:/, "");

    // 先发文本
    if (ctx.text?.trim()) {
      bridge.sendToSession(sessionId, {
        type: "reply_text",
        session_id: sessionId,
        text: ctx.text,
      });
    }

    // 再发音频
    if (ctx.mediaUrl) {
      bridge.sendToSession(sessionId, {
        type: "reply_audio",
        session_id: sessionId,
        audio_path: ctx.mediaUrl,
      });
    }

    return { ok: true };
  },
};

// ======================== Channel 插件定义 ========================

export const xiaozhiPlugin: ChannelPlugin<XiaozhiAccount> = {
  id: "xiaozhi",
  meta,
  capabilities,

  // 配置适配器
  config: {
    listAccountIds: (_cfg: OpenClawConfig) => ["default"],

    resolveAccount: (cfg: OpenClawConfig, _accountId?: string | null): XiaozhiAccount => {
      const section = (cfg as any).channels?.xiaozhi ?? {};
      return {
        id: "default",
        enabled: section.enabled !== false,
        port: section.port ?? 8765,
      };
    },

    isEnabled: (account: XiaozhiAccount) => account.enabled,
    isConfigured: () => true,
  },

  // Outbound 适配器
  outbound: xiaozhiOutbound,

  // Gateway 生命周期
  gateway: {
    startAccount: async (ctx) => {
      const account = ctx.account as XiaozhiAccount;

      console.log(`[xiaozhi] 启动 Bridge，端口 ${account.port}`);
      await startBridgeServer(account.port);
    },

    stopAccount: async () => {
      const bridge = getBridgeServer();
      if (bridge) {
        bridge.close();
      }
    },
  },
};
