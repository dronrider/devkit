import { existsSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

export const OpenCodeFaults = async (context) => {
  const { DevkitContinuation } = await import(pathToFileURL(process.env.DEVKIT_FIXTURE_OPENCODE_ADAPTER));
  const mode = process.env.DEVKIT_FIXTURE_OPENCODE_CASE;
  const state = process.env.XDG_STATE_HOME;
  const mark = (name) => writeFileSync(join(state, name), "");
  const client = context.client;
  let previousTail;
  let used = false;
  let releaseInput;
  const barrier = () => new Promise((resolve, reject) => {
    const deadline = setTimeout(() => reject(new Error("fixture barrier timed out")), 180_000);
    releaseInput = () => { clearTimeout(deadline); resolve(); };
  });
  const session = new Proxy(client.session, {
    get(target, key) {
      if (key === "messages" && (mode === "clarification" || mode === "restart-before-sdk")) {
        return async (input) => {
          const result = await target.messages(input);
          const last = result.data?.at(-1)?.info;
          if (!used && last?.role === "assistant" && last.finish === "stop") {
            if (previousTail === last.id) {
              used = true;
              mark("before-sdk");
              await barrier();
            }
            previousTail = last.id;
          }
          return result;
        };
      }
      if (key === "promptAsync" && (mode === "lost-receipt" || mode === "restart-after-sdk")) {
        return async (input) => {
          const result = await target.promptAsync(input);
          if (!used && result.response?.status === 204 &&
              input.body.parts.some((part) => part.metadata?.devkit_assignment)) {
            used = true;
            mark("after-sdk");
            if (mode === "lost-receipt") throw new Error("fixture dropped actual HTTP 204");
            await barrier();
          }
          return result;
        };
      }
      if (key === "prompt" && mode === "missing-notice") {
        return async (input) => {
          if (input.body.noReply && !existsSync(join(state, "allow-notice"))) {
            mark("missing-notice");
            throw new Error("fixture withheld the notice before SDK delivery");
          }
          return target.prompt(input);
        };
      }
      const value = Reflect.get(target, key, target);
      return typeof value === "function" ? value.bind(target) : value;
    },
  });
  const wrapped = new Proxy(client, {
    get(target, key) {
      if (key === "session") return session;
      const value = Reflect.get(target, key, target);
      return typeof value === "function" ? value.bind(target) : value;
    },
  });
  const hooks = await DevkitContinuation({ ...context, client: wrapped });
  return {
    ...hooks,
    async "chat.message"(input, output) {
      await hooks["chat.message"](input, output);
      if (output.parts.some((part) => part.text === "Уточнение задачи")) releaseInput?.();
    },
  };
};
