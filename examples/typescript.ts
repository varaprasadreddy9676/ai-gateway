/**
 * TypeScript example using the official OpenAI SDK (`baseURL`) and `fetch` for /v1/tasks.
 *
 * Requires: npm install openai
 */

import OpenAI from "openai";

const GATEWAY_URL = (process.env.GATEWAY_URL ?? "YOUR_GATEWAY_URL").replace(/\/+$/, "");
const APP_KEY = process.env.APP_KEY ?? "YOUR_APP_KEY";

// Configure the OpenAI SDK to target the gateway's /v1 prefix.
const client = new OpenAI({
  baseURL: `${GATEWAY_URL}/v1`,
  apiKey: APP_KEY,
});

interface GatewayErrorEnvelope {
  error: {
    type: string;
    message: string;
    request_id: string;
    details: unknown;
  };
}

interface TaskResponse {
  id: string;
  profile: string;
  status: "queued" | "running" | "succeeded" | "failed" | "timed_out" | "cancelled" | "canceled";
  input: {
    instructions: string;
    files?: Array<{ name: string; text: string }> | null;
  };
  created_at: string;
  result?: {
    text: string;
    structured?: unknown;
    input_tokens?: number;
    output_tokens?: number;
    files?: Array<{ name: string; size: number }>;
  };
  error?: {
    message: string;
  };
}

async function runChatExamples(): Promise<void> {
  // 1. List profiles usable by this application
  const models = await client.models.list();
  console.log("Usable profiles:", models.data.map((m) => m.id));

  // 2. Non-streaming chat completion against profile "chat-fast"
  // Note: the gateway rejects unknown fields on /v1/chat/completions, so only pass
  // `model`, `messages` (system/user/assistant), and `stream`.
  const completion = await client.chat.completions.create({
    model: "chat-fast",
    messages: [
      { role: "system", content: "Reply in one short sentence." },
      { role: "user", content: "What does ai-gateway route?" },
    ],
  });
  console.log("Chat response:", completion.choices[0]?.message?.content);

  // 3. Streaming chat completion
  const stream = await client.chat.completions.create({
    model: "chat-fast",
    messages: [{ role: "user", content: "Say hello in three words." }],
    stream: true,
  });
  process.stdout.write("Streamed response: ");
  for await (const chunk of stream) {
    const delta = chunk.choices[0]?.delta?.content;
    if (delta) {
      process.stdout.write(delta);
    }
  }
  process.stdout.write("\n");
}

async function runTaskExample(): Promise<void> {
  const res = await fetch(`${GATEWAY_URL}/v1/tasks?wait=60`, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${APP_KEY}`,
      "Content-Type": "application/json",
      "Idempotency-Key": `ts-example-${Date.now()}`,
    },
    body: JSON.stringify({
      profile: "chat-fast",
      input: {
        instructions: "Summarize input.txt.",
        files: [{ name: "input.txt", text: "Hello from TypeScript." }],
      },
    }),
  });

  if (!res.ok) {
    const errBody = (await res.json()) as GatewayErrorEnvelope;
    throw new Error(
      `Gateway error ${res.status} [${errBody.error.type}]: ${errBody.error.message} (request_id=${errBody.error.request_id})`
    );
  }

  const task = (await res.json()) as TaskResponse;
  console.log("Task result:", task.status, task.result?.text ?? task.error?.message);
}

async function main(): Promise<void> {
  await runChatExamples();
  await runTaskExample();
}

main().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
