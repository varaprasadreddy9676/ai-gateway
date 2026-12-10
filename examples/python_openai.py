"""OpenAI Python SDK example against ai-gateway (/v1/chat/completions and /v1/models).

Requires: pip install openai
"""

import os
from openai import APIStatusError, OpenAI

GATEWAY_URL = os.getenv("GATEWAY_URL", "YOUR_GATEWAY_URL")
APP_KEY = os.getenv("APP_KEY", "YOUR_APP_KEY")

# Point the official OpenAI client at the gateway's /v1 prefix.
client = OpenAI(
    base_url=f"{GATEWAY_URL.rstrip('/')}/v1",
    api_key=APP_KEY,
)


def main() -> None:
    # 1. List profiles available to this application
    models = client.models.list()
    print("Usable profiles:", [m.id for m in models.data])

    # 2. Non-streaming chat completion using a profile name as `model`.
    # Note: the gateway accepts model, messages, stream, max_tokens, user, tools,
    # tool_choice, parallel_tool_calls, response_format, temperature, top_p, stop,
    # seed and stream_options. Unknown fields return 400 invalid_request.
    # tools and a structured response_format require a profile backed by a model
    # engine; CLI-agent profiles reject them with 400 unsupported_feature.
    try:
        completion = client.chat.completions.create(
            model="chat-fast",
            messages=[
                {"role": "system", "content": "Be concise."},
                {"role": "user", "content": "What is a routing profile?"},
            ],
        )
        print("Non-stream response:", completion.choices[0].message.content)
        if completion.usage:
            print("Usage:", completion.usage.model_dump())
    except APIStatusError as exc:
        # Gateway error envelope: {"error": {"type", "message", "request_id", "details"}}
        print(f"Gateway error ({exc.status_code}):", exc.body)
        return

    # 3. Streaming chat completion (SSE chunks)
    print("Streaming response: ", end="", flush=True)
    stream = client.chat.completions.create(
        model="chat-fast",
        messages=[
            {"role": "user", "content": "List three short benefits of an AI gateway."},
        ],
        stream=True,
    )
    for chunk in stream:
        if chunk.choices and chunk.choices[0].delta.content:
            print(chunk.choices[0].delta.content, end="", flush=True)
        if chunk.usage:
            print(f"\nUsage: {chunk.usage.model_dump()}")
    print()


if __name__ == "__main__":
    main()
