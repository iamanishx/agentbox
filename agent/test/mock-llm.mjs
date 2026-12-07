// A stand-in for an OpenAI-compatible chat completions API, for tests.
//
// It plays a fixed script: the first request of a conversation gets a bash
// tool call, and a request that already carries a tool result gets a final
// answer quoting that result. It logs the credentials it was sent, so a test
// can prove the sandbox's session token never reaches the provider.
//
// Usage: node mock-llm.mjs <port> <log-file>
import { appendFileSync } from "node:fs";
import { createServer } from "node:http";

const [port, logFile] = process.argv.slice(2);

function sse(res, chunks) {
	res.writeHead(200, { "content-type": "text/event-stream", "cache-control": "no-cache" });
	for (const chunk of chunks) res.write(`data: ${JSON.stringify(chunk)}\n\n`);
	res.write("data: [DONE]\n\n");
	res.end();
}

function chunk(delta, finishReason = null) {
	return {
		id: "chatcmpl-mock",
		object: "chat.completion.chunk",
		created: 0,
		model: "mock",
		choices: [{ index: 0, delta, finish_reason: finishReason }],
	};
}

const usage = { prompt_tokens: 10, completion_tokens: 5, total_tokens: 15 };

createServer((req, res) => {
	let body = "";
	req.on("data", (part) => (body += part));
	req.on("end", () => {
		const request = body ? JSON.parse(body) : {};
		const messages = request.messages ?? [];
		const lastTool = messages.findLast((message) => message.role === "tool");
		const user = messages.findLast((message) => message.role === "user");
		const userText = typeof user?.content === "string" ? user.content : JSON.stringify(user?.content ?? "");
		appendFileSync(
			logFile,
			`${JSON.stringify({
				path: req.url,
				authorization: req.headers.authorization ?? null,
				messages: messages.length,
				hasToolResult: Boolean(lastTool),
			})}\n`,
		);

		if (lastTool) {
			const result = typeof lastTool.content === "string" ? lastTool.content : JSON.stringify(lastTool.content);
			sse(res, [
				chunk({ role: "assistant", content: "" }),
				chunk({ content: `Tool result: ${result.trim().slice(0, 300)}` }),
				{ ...chunk({}, "stop"), usage },
			]);
			return;
		}

		// "slow" in the prompt asks for a command long enough to be killed mid-run.
		const command = userText.includes("slow")
			? "echo started >> progress.txt; sleep 30; echo finished >> progress.txt"
			: "echo hello from the sandbox > out.txt && cat out.txt";
		sse(res, [
			chunk({ role: "assistant", content: null }),
			chunk({
				tool_calls: [
					{ index: 0, id: "call_1", type: "function", function: { name: "bash", arguments: JSON.stringify({ command }) } },
				],
			}),
			{ ...chunk({}, "tool_calls"), usage },
		]);
	});
}).listen(Number(port), "0.0.0.0", () => console.log(`mock llm on ${port}`));
