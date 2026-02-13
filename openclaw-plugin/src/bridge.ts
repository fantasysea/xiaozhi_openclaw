/**
 * bridge.ts — Go 服务器 ↔ OpenClaw Channel 插件 的 WebSocket 桥接服务
 *
 * 协议定义：
 *
 * Go → Bridge:
 *   { type: "audio", session_id, device_id?, data: "<base64 OGG>" }
 *   { type: "text",  session_id, device_id?, text: "用户文本" }
 *   { type: "abort", session_id }
 *   { type: "ping",  session_id }
 *
 * Bridge → Go:
 *   { type: "stt",        session_id, text: "识别结果" }
 *   { type: "reply_text", session_id, text: "AI 回复" }
 *   { type: "reply_audio",session_id, audio_path: "/path/to/tts.mp3" }
 *   { type: "done",       session_id }
 *   { type: "error",      session_id, message: "错误信息" }
 *   { type: "pong",       session_id }
 */

import { WebSocketServer, WebSocket } from "ws";
import * as fs from "fs";
import * as path from "path";
import * as os from "os";

// ======================== 运行时引用 ========================

let _runtime: any = null;
let _config: any = null;

export function setRuntime(runtime: any, config: any) {
  _runtime = runtime;
  _config = config;
}

// ======================== 协议类型 ========================

interface GoMessage {
  type: "audio" | "text" | "abort" | "ping";
  session_id: string;
  device_id?: string;
  data?: string; // base64 音频
  text?: string;
}

interface BridgeReply {
  type: "stt" | "reply_text" | "reply_audio" | "done" | "error" | "pong";
  session_id: string;
  text?: string;
  audio_path?: string;
  message?: string;
}

// ======================== 单例管理 ========================

let _bridge: BridgeServer | null = null;

export function getBridgeServer(): BridgeServer | null {
  return _bridge;
}

export async function startBridgeServer(port: number) {
  if (_bridge) _bridge.close();
  _bridge = new BridgeServer(port);
}

// ======================== BridgeServer ========================

class BridgeServer {
  private wss: WebSocketServer;
  private sessions = new Map<string, WebSocket>();

  constructor(port: number) {
    this.wss = new WebSocketServer({ port });
    this.wss.on("connection", (ws) => this.onConnection(ws));
    console.log(`[xiaozhi] Bridge WebSocket 服务已启动，端口 ${port}`);
  }

  // ---------- WebSocket 连接处理 ----------

  private onConnection(ws: WebSocket) {
    console.log("[xiaozhi] Go 服务器已连接");

    ws.on("message", async (raw) => {
      try {
        const msg: GoMessage = JSON.parse(raw.toString());
        if (msg.session_id) this.sessions.set(msg.session_id, ws);

        switch (msg.type) {
          case "audio":
            await this.handleAudio(msg);
            break;
          case "text":
            await this.handleText(msg);
            break;
          case "abort":
            // TODO: 中断当前处理
            break;
          case "ping":
            this.send(msg.session_id, { type: "pong", session_id: msg.session_id });
            break;
        }
      } catch (e) {
        console.error("[xiaozhi] 消息处理异常:", e);
      }
    });

    ws.on("close", () => {
      console.log("[xiaozhi] Go 服务器断开");
      for (const [sid, sock] of this.sessions) {
        if (sock === ws) this.sessions.delete(sid);
      }
    });
  }

  // ---------- 音频消息处理 ----------

  private async handleAudio(msg: GoMessage) {
    if (!msg.data) return;

    const sessionId = msg.session_id;
    const deviceId = msg.device_id || sessionId;

    // 保存音频到临时文件
    const audioBuffer = Buffer.from(msg.data, "base64");
    const audioPath = path.join(os.tmpdir(), `xiaozhi-${sessionId}-${Date.now()}.ogg`);
    fs.writeFileSync(audioPath, audioBuffer);

    try {
      // 分发到 OpenClaw Agent（含 STT → LLM → TTS），60秒超时
      await this.withTimeout(
        this.dispatchToAgent({ sessionId, deviceId, mediaPath: audioPath, mediaType: "audio/ogg" }),
        60_000,
        sessionId,
      );
    } finally {
      try { fs.unlinkSync(audioPath); } catch { /* ignore */ }
    }
  }

  /** 给 Promise 包裹超时，避免管道永久挂起 */
  private async withTimeout(p: Promise<void>, ms: number, sessionId: string): Promise<void> {
    let timer: ReturnType<typeof setTimeout>;
    const timeout = new Promise<void>((_, reject) => {
      timer = setTimeout(() => reject(new Error(`处理超时 (${ms}ms)`)), ms);
    });
    try {
      await Promise.race([p, timeout]);
    } catch (e: any) {
      this.send(sessionId, { type: "error", session_id: sessionId, message: e.message });
    } finally {
      clearTimeout(timer!);
    }
  }

  // ---------- 文本消息处理 ----------

  private async handleText(msg: GoMessage) {
    if (!msg.text) return;

    await this.dispatchToAgent({
      sessionId: msg.session_id,
      deviceId: msg.device_id || msg.session_id,
      body: msg.text,
    });
  }

  // ---------- 核心分发逻辑 ----------

  private async dispatchToAgent(params: {
    sessionId: string;
    deviceId: string;
    body?: string;
    mediaPath?: string;
    mediaType?: string;
  }) {
    const { sessionId, deviceId, body, mediaPath, mediaType } = params;

    if (!_runtime || !_config) {
      this.send(sessionId, { type: "error", session_id: sessionId, message: "插件运行时未初始化" });
      return;
    }

    try {
      // 路由到 Agent
      const route = _runtime.channel.routing.resolveAgentRoute({
        cfg: _config,
        channel: "xiaozhi",
        accountId: "default",
        peer: { kind: "direct", id: deviceId },
      });

      // 构建入站消息上下文
      const ctx: Record<string, unknown> = {
        Body: body || "",
        From: `xiaozhi:${deviceId}`,
        To: `xiaozhi:${sessionId}`,
        SessionKey: route.sessionKey,
        Provider: "xiaozhi",
        Surface: "xiaozhi",
        ChatType: "direct",
        AccountId: "default",
      };

      // 如果有音频附件，设置 Media 字段（OpenClaw 会自动 STT）
      if (mediaPath) {
        ctx.MediaPath = mediaPath;
        ctx.MediaType = mediaType || "audio/ogg";
      }

      // 通过 dispatchReplyWithBufferedBlockDispatcher 分发
      // 这会自动创建 dispatcher 并调用 agent 处理流程
      await _runtime.channel.reply.dispatchReplyWithBufferedBlockDispatcher({
        ctx,
        cfg: _config,
        dispatcherOptions: {
          deliver: async (payload: any, _info: any) => {
            await this.deliverReply(sessionId, payload);
          },
          onError: (err: any) => {
            console.error("[xiaozhi] Agent 处理出错:", err);
            this.send(sessionId, {
              type: "error",
              session_id: sessionId,
              message: String(err?.message || err),
            });
          },
        },
      });

      // 全部处理完成
      this.send(sessionId, { type: "done", session_id: sessionId });
    } catch (e: any) {
      console.error("[xiaozhi] 分发失败:", e);
      this.send(sessionId, {
        type: "error",
        session_id: sessionId,
        message: String(e?.message || e),
      });
    }
  }

  // ---------- 回复投递 ----------

  private async deliverReply(sessionId: string, payload: any) {
    // 发送文本回复
    if (payload.text) {
      this.send(sessionId, {
        type: "reply_text",
        session_id: sessionId,
        text: payload.text,
      });
    }

    // 如果 OpenClaw 已生成 TTS 音频（mediaUrl），直接转发
    if (payload.mediaUrl) {
      this.send(sessionId, {
        type: "reply_audio",
        session_id: sessionId,
        audio_path: payload.mediaUrl,
      });
      return;
    }

    // 否则，尝试通过 runtime TTS 生成音频
    if (payload.text && _runtime?.tts?.textToSpeechTelephony) {
      try {
        const audioPath = await _runtime.tts.textToSpeechTelephony(payload.text);
        if (audioPath) {
          this.send(sessionId, {
            type: "reply_audio",
            session_id: sessionId,
            audio_path: audioPath,
          });
        }
      } catch (e) {
        console.warn("[xiaozhi] runtime TTS 失败，Go 服务器需自行处理 TTS:", e);
      }
    }
  }

  // ---------- WebSocket 发送 ----------

  send(sessionId: string, reply: BridgeReply) {
    const ws = this.sessions.get(sessionId);
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify(reply));
    }
  }

  sendToSession(sessionId: string, data: any) {
    this.send(sessionId, data);
  }

  close() {
    for (const ws of this.sessions.values()) {
      try { ws.close(); } catch { /* ignore */ }
    }
    this.sessions.clear();
    this.wss.close();
    _bridge = null;
    console.log("[xiaozhi] Bridge WebSocket 服务已停止");
  }
}
