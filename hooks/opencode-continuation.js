import { execFile } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import { mkdirSync, readFileSync, realpathSync, readdirSync, renameSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

const version = "1.18.15";
const observationDelays = [75, 225, 500, 1000, 2000, 3500];
const taskPattern = /(?<![\p{L}\p{N}_])([A-ZА-Я]+-[0-9]+)(?![\p{L}\p{N}_])/gu;
const resumePattern = /^devkit resume ([A-ZА-Я]+-[0-9]+)$/;
const sessionPattern = /^ses_[0-9a-zA-Z]+$/;
const messagePattern = /^msg_([0-9a-f]{12})[0-9a-zA-Z]+$/;
const sameBinding = (a, b) => a?.run_id === b?.run_id && a?.project_id === b?.project_id && !!a;
const pathFor = (sid) => ({ path: { id: sid } });
const clientStopped = (outcome) => outcome?.outcome === "stopped" &&
  ["explicit_stop", "environment_unavailable"].includes(outcome.reason_code);
const failureReason = "OpenCode сообщил об ошибке выполнения.";

function agentctl(directory, task, request) {
  return new Promise((resolve, reject) => {
    const command = execFile("agentctl", ["continuation", task, "--json"], {
      cwd: directory, timeout: 10_000, maxBuffer: 256 * 1024,
    }, (error, stdout, stderr) => {
      if (error) return reject(new Error(stderr.trim() || error.message));
      try {
        const value = JSON.parse(stdout);
        if (value.version !== 1 || typeof value.outcome !== "string") {
          throw new Error("Неизвестный ответ agentctl continuation");
        }
        resolve(value);
      } catch (parseError) {
        reject(parseError);
      }
    });
    command.stdin.on("error", reject);
    command.stdin.end(JSON.stringify(request));
  });
}

async function data(promise) {
  const response = await promise;
  if (response.error || !response.data) {
    throw new Error(JSON.stringify(response.error ?? response.response.status));
  }
  return response.data;
}

function messageID(previous) {
  const match = messagePattern.exec(previous);
  if (!match) throw new Error("OpenCode изменил формат ID сообщения");
  const current = BigInt.asUintN(48, BigInt(Date.now()) << 12n);
  const next = BigInt("0x" + match[1]) + 1n;
  return "msg_" + (next > current ? next : current).toString(16).padStart(12, "0")
    + randomUUID().replaceAll("-", "").slice(0, 14);
}

function userText(entry) {
  if (entry?.info?.role !== "user" || !entry.parts.length ||
      entry.parts.some((part) => part.synthetic || part.ignored || part.metadata?.devkit_notice || part.type !== "text")) return "";
  return entry.parts.map((part) => part.text).join("\n").trim();
}

function correlatedInput(entry, delivery) {
  return !!delivery && entry?.info.id === delivery.messageID && entry.parts.some((part) =>
    part.synthetic && part.metadata?.devkit_assignment === delivery.id &&
    part.metadata?.devkit_attempt === delivery.attempt);
}

const reported = (task, error) => console.error(
  `devkit OpenCode ${task}: ${error.message}. План доступен через agentctl plan next ${task}.`);

export const DevkitContinuation = async ({ client, directory }) => {
  const project = realpathSync(directory);
  const key = createHash("sha256").update(project).digest("hex");
  const stateDir = join(process.env.XDG_STATE_HOME || join(homedir(), ".local", "state"), "devkit", "opencode", key);
  const runtimes = new Map();

  function runtime(sid) {
    if (!runtimes.has(sid)) runtimes.set(sid, { epoch: 0, pending: Promise.resolve() });
    return runtimes.get(sid);
  }

  function save(sid, record) {
    mkdirSync(stateDir, { recursive: true, mode: 0o700 });
    const target = join(stateDir, sid + ".json");
    const temp = target + "." + randomUUID();
    writeFileSync(temp, JSON.stringify(record), { mode: 0o600, flag: "wx" });
    renameSync(temp, target);
    runtime(sid).record = record;
  }

  function load(sid) {
    const active = runtime(sid);
    if (active.record) return active.record;
    try {
      const record = JSON.parse(readFileSync(join(stateDir, sid + ".json"), "utf8"));
      if (!/^[A-ZА-Я]+-[0-9]+$/.test(record.task) || !record.anchor || !record.binding?.run_id) {
        throw new Error("повреждена запись привязки OpenCode");
      }
      active.record = record;
      active.recovering = true;
      return record;
    } catch (error) {
      if (error.code !== "ENOENT") console.error(error);
      return undefined;
    }
  }

  function request(sid, record, op, more = {}) {
    return agentctl(project, record.task, {
      version: 1, op, claim_delivery: true,
      source: { adapter: "opencode", mode: "standalone", session_id: sid }, ...more,
    });
  }

  function sendEvent(sid, record, event) {
    return request(sid, record, "event", { binding: record.binding, event });
  }

  async function rootSession(sid) {
    const session = await data(client.session.get(pathFor(sid)));
    if (session.id !== sid || session.parentID || realpathSync(session.directory) !== project) {
      throw new Error("сеанс OpenCode должен быть корневым и принадлежать проекту");
    }
    if (session.version !== version) throw new Error(`ожидался OpenCode ${version}, получен ${session.version}`);
    return session;
  }

  function messages(sid) {
    return data(client.session.messages(pathFor(sid)));
  }

  function enqueue(sid, work) {
    const state = runtime(sid);
    state.pending = state.pending.then(work).catch((error) => reported(state.record?.task ?? "без привязки", error));
  }

  async function idle(sid) {
    const statuses = await data(client.session.status());
    return !statuses[sid] || statuses[sid].type === "idle";
  }

  async function prompt(sid, body, asynchronous) {
    const input = { ...pathFor(sid), body };
    const response = await (asynchronous ? client.session.promptAsync(input) : client.session.prompt(input));
    if (response.error || asynchronous && response.response.status !== 204) {
      throw new Error("OpenCode не подтвердил приём сообщения");
    }
  }

  function noticeFor(record, outcome) {
    if (!["question", "done", "stopped"].includes(outcome.outcome)) return undefined;
    const question = outcome.question;
    return {
      key: question?.id || [outcome.outcome, outcome.stage, outcome.reason].join("/"),
      questionID: question?.id,
      text: [...new Set([record.task, outcome.stage, question?.text, outcome.reason, outcome.resume]
        .filter(Boolean))].join("\n"),
    };
  }

  function noticeInHistory(sid, history, notice) {
    return history.find(({ info, parts }) =>
      info.id === notice.id && info.sessionID === sid && info.role === "user" &&
      parts.length === 1 && parts[0].type === "text" && !parts[0].synthetic &&
      parts[0].id === notice.partID && parts[0].metadata?.devkit_notice === notice.key &&
      parts[0].text === notice.text);
  }

  function confirmNotice(sid, record, notice, history) {
    if (!noticeInHistory(sid, history, notice)) return false;
    if (record.binding && !notice.confirmed) save(sid, { ...record, notice: { ...notice, confirmed: true } });
    return true;
  }

  async function show(sid, record, outcome, lastID, epoch) {
    const expected = noticeFor(record, outcome);
    if (!expected) return false;
    const state = runtime(sid);
    let notice = record.notice;
    const history = await messages(sid);
    if (notice?.key === expected.key && notice.text === expected.text &&
        confirmNotice(sid, record, notice, history)) return false;
    if (record.binding) {
      const current = await request(sid, record, "status");
      const currentNotice = noticeFor(record, current);
      if (!sameBinding(current.binding, record.binding) || currentNotice?.key !== expected.key ||
          currentNotice.text !== expected.text ||
          current.delivery && !clientStopped(current)) return false;
    }
    if (history.at(-1)?.info.id !== lastID || !await idle(sid) ||
        state.epoch !== epoch || state.blocked) return false;
    if (notice?.key !== expected.key || notice.text !== expected.text || !notice.partID) {
      const id = messageID(lastID);
      notice = { ...expected, id, partID: id.replace(/^msg_/, "prt_") };
    } else if (notice.confirmed) {
      notice = { ...notice, confirmed: false };
    }
    if (record.binding && notice !== record.notice) save(sid, { ...record, notice });
    try {
      await prompt(sid, {
        messageID: notice.id, noReply: true, parts: [{
          id: notice.partID, type: "text", text: notice.text,
          metadata: { devkit_notice: notice.key },
        }],
      }, false);
    } catch (error) {
      reported(record.task, error);
    }
    return !confirmNotice(sid, record, notice, await messages(sid));
  }

  function scheduleObservation(sid, source) {
    const state = runtime(sid);
    if (state.observation) return;
    const epoch = state.epoch;
    const token = {};
    state.observation = token;
    const run = (attempt) => {
      enqueue(sid, async () => {
        if (state.observation !== token || state.epoch !== epoch || state.blocked) {
          if (state.observation === token) state.observation = undefined;
          return;
        }
        let retry;
        try {
          retry = await observe(sid, source, epoch);
        } catch (error) {
          reported(state.record?.task ?? "без привязки", error);
          retry = true;
        }
        if (state.observation !== token) return;
        if (retry && attempt < observationDelays.length && state.epoch === epoch) {
          setTimeout(() => run(attempt + 1), observationDelays[attempt]);
        } else {
          state.observation = undefined;
        }
      });
    };
    run(0);
  }

  function invalidate(state) {
    state.epoch++;
    state.observation = undefined;
  }

  async function clearUnsent(sid, record) {
    const { unsent, ...next } = record;
    await sendEvent(sid, record, unsent);
    save(sid, next);
  }

  async function deliver(sid, record, outcome, last, input, epoch) {
    const assignment = outcome.assignment;
    if (!assignment || !sameBinding(outcome.binding, record.binding)) return;
    const state = runtime(sid);
    const deferOffer = async (evidence = last.id) => {
      // No SDK call was made for this offer. Let the native turn finish
      // and compute the next stage from its result.
      const unsent = {
        kind: "delivery", event_id: "deferred/" + assignment.id + "/" + assignment.attempt,
        assignment_id: assignment.id, attempt: assignment.attempt,
        delivery_state: "not_delivered", deferred: true, evidence_id: evidence,
      };
      const deferred = { ...record, unsent };
      save(sid, deferred);
      await clearUnsent(sid, deferred);
      return true;
    };
    let ready;
    try {
      const current = await request(sid, record, "status");
      if (!sameBinding(current.binding, record.binding) ||
          current.delivery?.assignment_id !== assignment.id || current.delivery.attempt !== assignment.attempt ||
          current.delivery.state !== "offered") return;
      if (!current.delivery.claim_required) {
        throw new Error("Для безопасной доставки требуется обновить agentctl.");
      }
      ready = current.outcome === "wait" && !state.blocked && state.epoch === epoch &&
        (await messages(sid)).at(-1)?.info.id === last.id && await idle(sid) &&
        !state.blocked && state.epoch === epoch;
    } catch (error) {
      reported(record.task, error);
      return deferOffer();
    }
    if (!ready) return deferOffer();
    const id = messageID(last.id);
    const delivery = { id: assignment.id, attempt: assignment.attempt, messageID: id };
    record = { ...record, delivery };
    save(sid, record);
    const receipt = {
      kind: "delivery", assignment_id: delivery.id, attempt: delivery.attempt, evidence_id: id,
    };
    const started = await sendEvent(sid, record, {
      ...receipt, event_id: "start/" + id, delivery_state: "unknown", begin_delivery: true,
    });
    if (started.reason_code !== "delivery_started" || started.delivery?.evidence_id !== id) return;
    if (state.blocked || state.epoch !== epoch) return deferOffer(id);
    try {
      await prompt(sid, {
        model: input.info.model, agent: input.info.agent,
        messageID: id, parts: [{
          type: "text", text: assignment.instruction, synthetic: true,
          metadata: { devkit_assignment: delivery.id, devkit_attempt: delivery.attempt },
        }],
      }, true);
    } catch (error) {
      await sendEvent(sid, record, { ...receipt, event_id: "unknown/" + id, delivery_state: "unknown" });
      throw error;
    }
    await sendEvent(sid, record, { ...receipt, event_id: "accepted/" + id, delivery_state: "accepted" });
  }

  async function observe(sid, eventType, epoch) {
    const record = load(sid);
    const state = runtime(sid);
    if ((!record && !state.resume) || state.blocked) return false;
    if (!await idle(sid)) return true;
    await rootSession(sid);
    const history = await messages(sid);
    if (state.epoch !== epoch || state.blocked) return false;
    const last = history.at(-1)?.info;
    const status = record ? await request(sid, record, "status") : undefined;
    if (record && !sameBinding(status.binding, record.binding)) return false;
    if (state.epoch !== epoch || state.blocked) return false;
    if (record?.unsent) {
      await clearUnsent(sid, record);
      return true;
    }
    const input = last?.role === "assistant" && last.sessionID === sid
      ? history.find(({ info }) => info.id === last.parentID) : undefined;
    if (state.recovering && status?.delivery?.claim_required && status.delivery.state === "offered") {
      if (!input || input.info.sessionID !== sid || input.info.role !== "user" ||
          !last.time?.completed || last.error || last.finish !== "stop") return true;
      const delivery = status.delivery;
      const outcome = await sendEvent(sid, record, {
        kind: "delivery", event_id: "recover-unsent/" + delivery.assignment_id + "/" + delivery.attempt,
        assignment_id: delivery.assignment_id, attempt: delivery.attempt,
        delivery_state: "not_delivered", evidence_id: last.id, deferred: status.outcome !== "wait",
      });
      state.recovering = false;
      if (outcome.outcome === "dispatch") return deliver(sid, record, outcome, last, input, epoch);
      if (outcome.outcome === "ignored") return false;
      await show(sid, record, outcome, last.id, epoch);
      return true;
    }
    state.recovering = false;
    if (state.resume && state.resume.id === input?.info.id && last.time?.completed &&
        input.info.role === "user" && input.info.sessionID === sid &&
        (!state.latestInput || input.info.id >= state.latestInput) &&
        resumePattern.exec(userText(input))?.[1] === state.resume.task &&
        !last.error && last.finish === "stop") {
      const { task } = state.resume;
      state.resume = undefined;
      const outcome = await request(sid, { task }, "resume");
      if (!outcome.binding) {
        return show(sid, { task }, outcome, last.id, epoch);
      }
      const next = { task, binding: outcome.binding, anchor: input.info.id };
      save(sid, next);
      if (outcome.outcome === "dispatch") return deliver(sid, next, outcome, last, input, epoch);
      return show(sid, next, outcome, last.id, epoch);
    }
    if (clientStopped(status)) {
      if (!last || last.sessionID !== sid) return true;
      const parent = history.find(({ info }) => info.id === record.delivery?.messageID);
      const completed = correlatedInput(parent, record.delivery) && history.findLast(({ info }) =>
        info.sessionID === sid && info.role === "assistant" && info.time?.completed &&
        info.parentID === parent.info.id && (status.reason_code === "explicit_stop" || info.error));
      if (status.delivery && completed) {
        await sendEvent(sid, record, {
          kind: "turn_end", event_id: status.reason_code + "/" + completed.info.id, turn_id: parent.info.id,
          assignment_id: record.delivery.id, attempt: record.delivery.attempt,
        });
      }
      const noticePending = await show(sid, record, status, last.id, epoch);
      return noticePending || Boolean(status.delivery && !completed);
    }
    if (last?.role === "user" && record?.notice?.id === last.id &&
        noticeInHistory(sid, history, record.notice)) {
      if (!status.delivery && noticeFor(record, status)) return show(sid, record, status, last.id, epoch);
      return false;
    }
    if (last?.role !== "assistant" || !last.time?.completed || last.sessionID !== sid) return true;
    if (input?.info.role !== "user" || input.info.sessionID !== sid ||
        state.latestInput && input.info.id < state.latestInput) return true;
    if (!record || input.info.id < record.anchor) return;
    const marked = correlatedInput(input, record.delivery);
    if (last.error || last.finish !== "stop") {
      if (last.error?.name === "MessageAbortedError" || state.aborted === record.binding.run_id) {
        const stopped = await request(sid, record, "stop", { binding: record.binding });
        await sendEvent(sid, record, {
          kind: "turn_end", event_id: "aborted/" + last.id, turn_id: input.info.id,
          ...(marked ? { assignment_id: record.delivery.id, attempt: record.delivery.attempt } : {}),
        });
        return show(sid, record, stopped, last.id, epoch);
      }
      if (last.error) {
        await sendEvent(sid, record, {
          kind: "environment", event_id: "error/" + last.id,
          environment_state: "unavailable", reason: failureReason,
        });
        return true;
      }
      return !last.finish || last.finish === "tool-calls";
    }
    if (status.delivery && !marked) return !!record.delivery && input.info.id < record.delivery.messageID;
    if (!marked && !userText(input)) return false;
    if (marked && status.delivery && status.delivery.state !== "accepted") {
      await sendEvent(sid, record, {
        kind: "delivery", event_id: "accepted/" + input.info.id, evidence_id: input.info.id,
        assignment_id: record.delivery.id, attempt: record.delivery.attempt, delivery_state: "accepted",
      });
    }
    if (!status.delivery && noticeFor(record, status)) {
      return show(sid, record, status, last.id, epoch);
    }
    let outcome = await sendEvent(sid, record, {
      kind: "result", event_id: eventType + "/" + last.id, result_id: last.id,
      turn_id: input.info.id, message_id: input.info.id, finish_reason: last.finish,
      ...(marked ? { assignment_id: record.delivery.id, attempt: record.delivery.attempt } : {}),
    });
    if (outcome.outcome === "dispatch") return deliver(sid, record, outcome, last, input, epoch);
    if (state.epoch !== epoch || state.blocked) return;
    if (state.wake && outcome.outcome === "wait" && outcome.wait_id &&
        outcome.reason_code === "environment_blocked") {
      const wake = state.wake;
      state.wake = undefined;
      outcome = await sendEvent(sid, record, {
        kind: "wake", event_id: "wake/" + wake, wait_id: outcome.wait_id,
      });
    }
    if (outcome.outcome === "dispatch") {
      return deliver(sid, record, outcome, last, input, epoch);
    } else if (await idle(sid) && state.epoch === epoch) {
      return show(sid, record, outcome, last.id, epoch);
    }
  }

  try {
    for (const file of readdirSync(stateDir)) {
      if (!file.endsWith(".json") || !sessionPattern.test(file.slice(0, -5))) continue;
      const sid = file.slice(0, -5);
      scheduleObservation(sid, "restore");
    }
  } catch (error) {
    if (error.code !== "ENOENT") console.error(error);
  }

  return {
    async "experimental.chat.system.transform"({ sessionID }, output) {
      if (!sessionPattern.test(sessionID ?? "") || load(sessionID)) return;
      try {
        await rootSession(sessionID);
        output.system.push("При взятии задачи devkit по её ID после успешного shipctl start вызови devkit_bind_task в этой сессии.");
      } catch (error) {
        console.error("devkit OpenCode: " + error.message);
      }
    },
    tool: {
      devkit_bind_task: {
        description: "Bind the current root session to the single task ID in the user's message, after successfully starting the task with devkit.",
        args: {},
        async execute(_args, context) {
          const sid = context.sessionID;
          if (!sessionPattern.test(sid) || realpathSync(context.directory) !== project) {
            throw new Error("Чужая сессия OpenCode");
          }
          await rootSession(sid);
          const latest = (await messages(sid)).findLast(({ info }) => info.role === "user");
          const ids = [...new Set([...userText(latest).matchAll(taskPattern)].map((match) => match[1]))];
          if (ids.length !== 1) throw new Error("Укажите один ID задачи в исходном сообщении");
          const task = ids[0];
          const existing = load(sid);
          if (existing && existing.task !== task) throw new Error("Сессия уже связана с задачей " + existing.task);
          const result = await request(sid, { task }, "bind");
          if (!result.binding) return [task, result.reason, result.resume].filter(Boolean).join("\n");
          const confirmation = await request(sid, { task }, "status");
          if (!sameBinding(result.binding, confirmation.binding)) throw new Error("Не удалось сверить привязку");
          save(sid, existing || { task, binding: result.binding, anchor: latest.info.id });
          return `${task} связана с корневой сессией OpenCode`;
        },
      },
    },
    async "chat.message"(input, output) {
      const sid = input.sessionID;
      if (!sessionPattern.test(sid)) return;
      const text = userText({ info: output.message, parts: output.parts });
      const record = load(sid);
      const state = runtime(sid);
      if (record && !output.parts.some((part) => part.metadata?.devkit_notice)) {
        state.latestInput = output.message.id;
        invalidate(state);
      }
      if (!text) return;
      const resume = resumePattern.exec(text);
      if (resume && (!record || record.task === resume[1])) {
        state.resume = { id: output.message.id, task: resume[1] };
      }
      if (!record) return;
      try {
        if (text === "devkit stop " + record.task) {
          await request(sid, record, "stop", { binding: record.binding });
          scheduleObservation(sid, "stop");
          return;
        }
        const notice = record.notice;
        const questionID = notice?.questionID;
        if (!questionID || !notice.confirmed || output.message.id <= notice.id) return;
        const epoch = state.epoch;
        await rootSession(sid);
        const visible = noticeInHistory(sid, await messages(sid), notice);
        if (!visible || !(visible.info.time?.created < output.message.time?.created)) return;
        const status = await request(sid, record, "status");
        if (!sameBinding(status.binding, record.binding) || status.outcome !== "question" ||
            status.question?.id !== questionID || noticeFor(record, status)?.text !== notice.text ||
            state.record?.notice !== notice || state.epoch !== epoch || state.blocked) return;
        await sendEvent(sid, record, {
          kind: "reply", event_id: "reply/" + output.message.id, message_id: output.message.id,
          question_id: questionID, text,
        });
      } catch (error) {
        reported(record.task, error);
      }
    },
    event({ event }) {
      const props = event.properties;
      const sid = props?.sessionID ?? props?.info?.sessionID;
      if (!sessionPattern.test(sid ?? "")) return;
      const state = runtime(sid);
      const record = load(sid);
      if (!record && !state.resume) return;
      if (event.type === "permission.asked" || event.type === "question.asked" || event.type === "session.error") {
        if (!record) return;
        invalidate(state);
        state.blocked = event.type !== "session.error";
        const aborted = event.type === "session.error" && props.error?.name === "MessageAbortedError";
        if (aborted) state.aborted = record.binding.run_id;
        const blocked = state.blocked;
        enqueue(sid, async () => {
          if (aborted) {
            await request(sid, record, "stop", { binding: record.binding });
            scheduleObservation(sid, "abort");
            return;
          }
          await sendEvent(sid, record, {
            kind: "environment", event_id: props.id || randomUUID(),
            environment_state: blocked ? "blocked" : "unavailable",
            reason: blocked ? "Событие OpenCode " + event.type : failureReason,
          });
          if (!blocked) scheduleObservation(sid, "error");
        });
      } else if (event.type === "question.replied" || event.type === "question.rejected" ||
                 event.type === "permission.replied") {
        state.blocked = false;
        state.wake = event.type === "question.rejected" || props.reply === "reject" ? undefined : props.requestID || props.id;
        invalidate(state);
      } else if (event.type === "session.status" && props.status.type !== "idle") {
        invalidate(state);
      } else if (event.type === "session.idle" || event.type === "session.status" ||
                 event.type === "message.updated" && props.info?.role === "assistant" && props.info.time?.completed) {
        scheduleObservation(sid, event.type);
      }
    },
  };
};
