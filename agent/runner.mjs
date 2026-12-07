// The agent process that runs inside a sandbox.
//
// It is given three values and nothing else: SESSION_TOKEN, GATEWAY_URL and
// SESSION_ID. Every model call goes to the gateway, which swaps the session
// token for the real API key. Conversation state is committed to a SQLite file
// under STATE_DIR before anything is acted on, so a new sandbox started with
// the same STATE_DIR and REQUEST_ID carries on where a dead one stopped.
//
// Usage: node runner.mjs "<prompt>"
import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { BACKGROUND_CONTEXT } from "@earendil-works/chord/context";
import { createProvider } from "@earendil-works/pi-ai";
import { openAICompletionsApi } from "@earendil-works/pi-ai/api/openai-completions.lazy";
import { createModels } from "@earendil-works/pi-ai/models";
import { AssistantEntry, createRegistry, Harness } from "@earendil-works/pi-durable";
import { NodeExecutionEnv } from "@earendil-works/pi-durable/env/node";
import { openNodeSqliteStorage } from "@earendil-works/pi-durable/storage/sqlite/node";
import { createCodingTools } from "@earendil-works/pi-durable/tools";

function required(name) {
	const value = process.env[name];
	if (!value) {
		console.error(`${name} must be set`);
		process.exit(2);
	}
	return value;
}

const token = required("SESSION_TOKEN");
const gatewayUrl = required("GATEWAY_URL").replace(/\/+$/, "");
const sessionId = required("SESSION_ID");
const modelId = process.env.MODEL_ID ?? "default";
const stateDir = process.env.STATE_DIR ?? "/state";
const workDir = process.env.WORK_DIR ?? "/workspace";
// The same REQUEST_ID after a restart finds the same submission instead of
// asking the question twice.
const requestId = process.env.REQUEST_ID ?? `${sessionId}-1`;
const prompt = process.argv.slice(2).join(" ");
if (!prompt) {
	console.error('usage: node runner.mjs "<prompt>"');
	process.exit(2);
}

// Commands the agent runs inherit this process's environment, so the token
// must not stay in it. It is useless outside this sandbox's network anyway.
for (const name of ["SESSION_TOKEN", "GATEWAY_URL", "SESSION_ID"]) delete process.env[name];

const baseUrl = `${gatewayUrl}/llm/v1`;
const gateway = createProvider({
	id: "gateway",
	name: "agentbox gateway",
	baseUrl,
	auth: { apiKey: { name: "agentbox session token", resolve: async () => ({ auth: { apiKey: token } }) } },
	models: [
		{
			id: modelId,
			name: modelId,
			api: "openai-completions",
			provider: "gateway",
			baseUrl,
			reasoning: false,
			input: ["text"],
			cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
			contextWindow: Number(process.env.MODEL_CONTEXT_WINDOW ?? 128000),
			maxTokens: Number(process.env.MODEL_MAX_TOKENS ?? 16000),
		},
	],
	api: openAICompletionsApi(),
});

const context = BACKGROUND_CONTEXT;
const models = createModels();
models.setProvider(gateway);
const registry = createRegistry();
registry.install(createCodingTools());

mkdirSync(stateDir, { recursive: true });
mkdirSync(workDir, { recursive: true });
const storage = await openNodeSqliteStorage(join(stateDir, "session.sqlite"));
const harness = await Harness.open(
	storage,
	{
		models,
		registry,
		env: ({ cwd }) => new NodeExecutionEnv({ cwd: cwd ?? workDir }),
		onReport: (report) => console.error(`[report] ${report.kind}: ${report.error?.message ?? ""}`),
	},
	context,
);

const instructions =
	process.env.AGENT_INSTRUCTIONS ??
	`You are a coding agent working in ${workDir}. Use your tools to read and change files and to run commands. ` +
		"When the task is done, reply with a short summary of what you did.";
const root = await harness.root(context, {
	agent: { model: { provider: "gateway", modelId }, cwd: workDir, instructions },
});
harness.resume(); // continue any run a previous process left unfinished

const submission = await root.submit({ type: "input", content: prompt, requestId }, context);
const settled = await submission.wait(context);

let exitCode = 0;
if (settled.status === "done" && settled.type === "input") {
	const answer = await root.commit((tx) => tx.entry(AssistantEntry, settled.answer), context);
	const text = (answer?.model ?? [])
		.flatMap((message) => message.content ?? [])
		.filter((part) => part.type === "text")
		.map((part) => part.text)
		.join("");
	console.log(text);
} else {
	console.error(`run did not produce an answer: ${JSON.stringify(settled)}`);
	exitCode = 1;
}
await harness.close(context);
process.exit(exitCode);
