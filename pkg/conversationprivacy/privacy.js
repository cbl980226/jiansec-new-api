// Conversation privacy rules. Author: QuantumNous
const CATEGORIES = ["email", "phone", "id_card", "bank_card", "api_key", "password", "ipv4"];
const DEFAULT_CATEGORIES = ["email", "phone", "id_card", "bank_card", "api_key", "password"];

export const settings = { schema: {
  type: "object",
  properties: {
    categories: {
      type: "array",
      title: { en: "Built-in types", zh: "内置类型" },
      description: { en: "Types of information to replace", zh: "要替换的信息类型" },
      default: DEFAULT_CATEGORIES,
      uniqueItems: true,
      items: {
        type: "string",
        title: { en: "Type", zh: "类型" },
        description: { en: "Type of information", zh: "信息类型" },
        enum: CATEGORIES,
        enumTitles: [
          { en: "Email addresses", zh: "邮箱地址" },
          { en: "Phone numbers", zh: "电话号码" },
          { en: "ID card numbers", zh: "身份证号" },
          { en: "Bank card numbers", zh: "银行卡号" },
          { en: "API keys and tokens", zh: "API 密钥和令牌" },
          { en: "Passwords", zh: "密码" },
          { en: "IPv4 addresses", zh: "IPv4 地址" },
        ],
      },
    },
    rules: {
      type: "array",
      title: { en: "Custom rules", zh: "自定义规则" },
      description: { en: "Regular expressions applied after the built-in types", zh: "在内置类型之后应用的正则表达式" },
      default: [],
      maxItems: 50,
      items: {
        type: "object",
        title: { en: "Rule", zh: "规则" },
        description: { en: "Text to replace", zh: "要替换的文本" },
        required: ["pattern"],
        properties: {
          pattern: {
            type: "string",
            format: "regex",
            title: { en: "Regular expression", zh: "正则表达式" },
            description: { en: "Text that matches is replaced", zh: "匹配到的文本会被替换" },
            minLength: 1,
            maxLength: 1024,
            examples: ["EMP-\\d{6}"],
          },
          replacement: {
            type: "string",
            title: { en: "Replacement text", zh: "替换文本" },
            description: { en: "Leave empty to use the default replacement text", zh: "留空时使用默认替换文本" },
            maxLength: 64,
            examples: ["[EMPLOYEE_ID]"],
          },
          id: {
            type: "string",
            title: { en: "Rule ID", zh: "规则 ID" },
            description: {
              en: "Recorded in logs when the rule matches; leave empty to number rules in order",
              zh: "命中时记录在日志中，留空时按顺序编号",
            },
            maxLength: 64,
            examples: ["employee-id"],
          },
        },
      },
    },
    replacement: {
      type: "string",
      title: { en: "Default replacement text", zh: "默认替换文本" },
      description: { en: "Text that replaces each match", zh: "替换每处匹配的文本" },
      default: "[REDACTED]",
      minLength: 1,
      maxLength: 64,
    },
    finalCheck: {
      type: "string",
      title: { en: "Check before sending", zh: "发送前检查" },
      description: {
        en: "Action when the request to be sent still contains such information",
        zh: "即将发送的请求仍含此类信息时的处理方式",
      },
      enum: ["reject", "off"],
      enumTitles: [
        { en: "Reject the request", zh: "拒绝请求" },
        { en: "Off", zh: "关闭" },
      ],
      default: "reject",
    },
    // Kept so older request privacy profiles can still be validated.
    replies: {
      type: "boolean",
      title: { en: "Mask replies", zh: "遮盖回复" },
      description: {
        en: "Also mask these types and rules in model replies",
        zh: "同时遮盖模型回复中的这些类型和规则",
      },
      default: false,
    },
  },
} };

const ID_CARD_WEIGHTS = [7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2];
const ID_CARD_CHECK_CODES = "10X98765432";

// Mainland resident ID: area, birth date, sequence and the check code of
// GB 11643-1999.
function validIdCard(value) {
  let sum = 0;
  for (let i = 0; i < 17; i++) sum += Number(value[i]) * ID_CARD_WEIGHTS[i];
  return ID_CARD_CHECK_CODES[sum % 11] === value[17].toUpperCase();
}

function passesLuhn(value) {
  const digits = value.replace(/[ -]/g, "");
  let sum = 0;
  for (let i = 0; i < digits.length; i++) {
    let digit = Number(digits[digits.length - 1 - i]);
    if (i % 2 === 1) {
      digit *= 2;
      if (digit > 9) digit -= 9;
    }
    sum += digit;
  }
  return sum % 10 === 0;
}

// Real keys are random and carry digits; this keeps out prose such as a long
// hyphenated name after "sk-".
function looksRandom(value) {
  return /\d/.test(value) && /[A-Za-z]/.test(value);
}

// Asset names such as icon@2x.png have the shape of an address.
function isNotFileName(value) {
  return !/\.(?:png|jpe?g|gif|webp|svg)$/i.test(value);
}

// Loopback and unspecified addresses identify no one.
function isRoutableAddress(value) {
  return !/^(?:0|127)\./.test(value);
}

// Conservative shapes: each one needs a boundary on both sides, and numbers
// pass their check digit before anything is replaced. Order matters: an
// email such as 13812345678@qq.com is replaced whole before the phone rule
// runs.
const BUILT_IN_RULES = {
  password: { matches: labeledPasswords },
  api_key: {
    regex:
      /\b(?:sk-[A-Za-z0-9_-]{20,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35}|gh[opsur]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,}|xox[abposr]-[A-Za-z0-9-]{10,})(?![A-Za-z0-9_-])|\b([Bb]earer[ \t]+)[A-Za-z0-9._~+/-]{20,}=*/g,
    valid: looksRandom,
    keepPrefix: true,
  },
  email: {
    regex: /\b[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9-]{1,63}(?:\.[A-Za-z0-9-]{1,63}){0,8}\.[A-Za-z]{2,24}\b/g,
    valid: isNotFileName,
  },
  id_card: {
    regex: /\b[1-8]\d{5}(?:18|19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]\b/g,
    valid: validIdCard,
  },
  // Payment cards start with 2-6, which also keeps out millisecond timestamps.
  bank_card: {
    regex: /\b[2-6]\d{12,18}\b|\b[2-6]\d{3}(?:[ -]\d{4}){3}(?:[ -]\d{1,3})?\b/g,
    valid: passesLuhn,
  },
  // Mainland mobile numbers, optionally grouped 3-4-4, and E.164 numbers
  // with their leading plus.
  phone: {
    regex: /(?<![A-Za-z0-9_+])\+[1-9]\d{7,14}\b|\b1[3-9]\d(?:[ -]?\d{4}){2}\b/g,
  },
  ipv4: {
    regex: /(?<![A-Za-z0-9_.])(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(?![A-Za-z0-9_]|\.\d)/g,
    valid: isRoutableAddress,
  },
};
const BUILT_IN_ORDER = ["password", "api_key", "email", "id_card", "bank_card", "phone", "ipv4"];

const TEXT_PART_TYPES = ["text", "input_text", "output_text"];
const MEDIA_PLACEHOLDER = /^\[media:\d+\]$/;

function isObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function pushText(fields, path, value) {
  if (typeof value === "string" && value !== "" && !MEDIA_PLACEHOLDER.test(value)) {
    fields.push({ path: path, text: value });
  }
}

// Message content: a string, or parts in the OpenAI, Responses, Claude or
// Gemini shape. Claude tool results nest their own content, and a Claude
// document may carry its text in the body.
function collectContent(fields, path, content) {
  if (typeof content === "string") {
    pushText(fields, path, content);
    return;
  }
  if (!Array.isArray(content)) return;
  for (let i = 0; i < content.length; i++) {
    const part = content[i];
    const partPath = path + "/" + i;
    if (typeof part === "string") {
      pushText(fields, partPath, part);
      continue;
    }
    if (!isObject(part) || part.thought === true) continue;
    if (typeof part.text === "string" && (part.type === undefined || TEXT_PART_TYPES.includes(part.type))) {
      pushText(fields, partPath + "/text", part.text);
    } else if (part.type === "tool_result") {
      collectContent(fields, partPath + "/content", part.content);
    } else if (part.type === "document" && isObject(part.source)) {
      if (part.source.type === "text") pushText(fields, partPath + "/source/data", part.source.data);
      else if (part.source.type === "content") collectContent(fields, partPath + "/source/content", part.source.content);
    }
  }
}

// Task text fields beside prompt: negative prompts, and song lyrics and
// descriptions.
const TASK_TEXT_KEYS = ["negative_prompt", "negativePrompt", "lyrics", "gpt_description_prompt"];

// The user-visible text of a request in any of the four formats, with the
// JSON Pointer of each string: chat messages, Claude system, Responses
// instructions and input, Gemini contents and system instruction, and the
// prompt of image and completion requests. Task submissions add their
// prompts: at the top level, under input or parameters, in instances and in
// content parts.
function collectTexts(body) {
  const fields = [];
  if (!isObject(body)) return fields;
  if (Array.isArray(body.messages)) {
    for (let i = 0; i < body.messages.length; i++) {
      const message = body.messages[i];
      if (!isObject(message)) continue;
      const start = fields.length;
      collectContent(fields, "/messages/" + i + "/content", message.content);
      if (["user", "tool", "function", "assistant", "system", "developer"].includes(message.role)) {
        for (let j = start; j < fields.length; j++) fields[j].role = message.role;
      }
    }
  }
  collectContent(fields, "/system", body.system);
  pushText(fields, "/instructions", body.instructions);
  collectContent(fields, "/prompt", body.prompt);
  if (typeof body.input === "string") pushText(fields, "/input", body.input);
  else if (Array.isArray(body.input)) {
    for (let i = 0; i < body.input.length; i++) {
      const item = body.input[i];
      const itemPath = "/input/" + i;
      if (typeof item === "string") {
        pushText(fields, itemPath, item);
        continue;
      }
      if (!isObject(item)) continue;
      if (item.content !== undefined) collectContent(fields, itemPath + "/content", item.content);
      else if (item.type === "function_call_output") collectContent(fields, itemPath + "/output", item.output);
      else if (TEXT_PART_TYPES.includes(item.type)) pushText(fields, itemPath + "/text", item.text);
    }
  }
  if (Array.isArray(body.contents)) {
    for (let i = 0; i < body.contents.length; i++) {
      const content = body.contents[i];
      if (isObject(content)) collectContent(fields, "/contents/" + i + "/parts", content.parts);
    }
  }
  for (const key of ["systemInstruction", "system_instruction"]) {
    if (isObject(body[key])) collectContent(fields, "/" + key + "/parts", body[key].parts);
  }
  for (const key of TASK_TEXT_KEYS) collectContent(fields, "/" + key, body[key]);
  if (isObject(body.input)) {
    collectContent(fields, "/input/prompt", body.input.prompt);
    pushText(fields, "/input/negative_prompt", body.input.negative_prompt);
    if (Array.isArray(body.input.messages)) {
      for (let i = 0; i < body.input.messages.length; i++) {
        const message = body.input.messages[i];
        if (isObject(message)) collectContent(fields, "/input/messages/" + i + "/content", message.content);
      }
    }
  }
  if (isObject(body.parameters)) pushText(fields, "/parameters/negative_prompt", body.parameters.negative_prompt);
  if (Array.isArray(body.instances)) {
    for (let i = 0; i < body.instances.length; i++) {
      if (isObject(body.instances[i])) pushText(fields, "/instances/" + i + "/prompt", body.instances[i].prompt);
    }
  }
  if (Array.isArray(body.content)) collectContent(fields, "/content", body.content);
  return fields;
}

// Only end-user text and tool outputs enter the model. In particular, Claude
// document sources, model history and Responses tool arguments stay out.
export function collectGuardTexts(body, format) {
  const fields = [];
  if (!isObject(body)) return fields;
  if (format === "openai" || format === "claude") {
    if (!Array.isArray(body.messages)) return fields;
    for (let i = 0; i < body.messages.length; i++) {
      const message = body.messages[i];
      if (!isObject(message)) continue;
      const role = message.role;
      if (role !== "user" && !(format === "openai" && (role === "tool" || role === "function"))) continue;
      collectGuardContent(fields, "/messages/" + i + "/content", message.content, role, format);
    }
  } else if (format === "openai_responses") {
    if (typeof body.input === "string") pushGuardText(fields, "/input", body.input, "user");
    if (!Array.isArray(body.input)) return fields;
    for (let i = 0; i < body.input.length; i++) {
      const item = body.input[i];
      const path = "/input/" + i;
      if (typeof item === "string") pushGuardText(fields, path, item, "user");
      if (!isObject(item)) continue;
      if (item.role === "user" && (item.type === undefined || item.type === "message")) {
        collectGuardContent(fields, path + "/content", item.content, "user", format);
      } else if (["function_call_output", "custom_tool_call_output", "local_shell_call_output", "apply_patch_call_output", "mcp_call"].includes(item.type)) {
        collectGuardContent(fields, path + "/output", item.output, "tool", format);
      } else if (item.type === "input_text" && item.role === undefined) {
        pushGuardText(fields, path + "/text", item.text, "user");
      } else if (item.type === "file_search_call" && Array.isArray(item.results)) {
        for (let j = 0; j < item.results.length; j++) {
          pushGuardText(fields, path + "/results/" + j + "/text", item.results[j]?.text, "tool");
        }
      } else if (item.type === "code_interpreter_call" && Array.isArray(item.outputs)) {
        for (let j = 0; j < item.outputs.length; j++) {
          const output = item.outputs[j];
          if (output?.type === "logs") pushGuardText(fields, path + "/outputs/" + j + "/logs", output.logs, "tool");
        }
      } else if (item.type === "shell_call_output" && Array.isArray(item.output)) {
        for (let j = 0; j < item.output.length; j++) {
          const output = item.output[j];
          if (!isObject(output)) continue;
          for (const stream of ["stdout", "stderr"]) pushGuardText(fields, path + "/output/" + j + "/" + stream, output[stream], "tool");
        }
      }
    }
  }
  return fields;
}

function pushGuardText(fields, path, text, role) {
  if (typeof text === "string" && text && !MEDIA_PLACEHOLDER.test(text)) fields.push({ path, text, role });
}

function collectGuardContent(fields, path, content, role, format) {
  if (!Array.isArray(content)) {
    pushGuardText(fields, path, content, role);
    return;
  }
  for (let i = 0; i < content.length; i++) {
    const part = content[i];
    const partPath = path + "/" + i;
    if (!isObject(part)) continue;
    if (part.type === "text" || (format === "openai_responses" && TEXT_PART_TYPES.includes(part.type))) {
      pushGuardText(fields, partPath + "/text", part.text, role);
    } else if (format === "claude" && role === "user" && part.type === "tool_result") {
      collectGuardContent(fields, partPath + "/content", part.content, "tool", format);
    }
  }
}

// Built-in types in their fixed order, then the custom rules. A custom rule
// without an id is named by its position in the list: rule-1, rule-2. Go-style
// patterns often start with (?i); JavaScript takes it as a flag.
function activeRules(config) {
  const defaultReplacement = config.replacement || "[REDACTED]";
  const categories = config.categories || DEFAULT_CATEGORIES;
  const rules = [];
  for (const category of BUILT_IN_ORDER) {
    if (!categories.includes(category)) continue;
    const builtIn = BUILT_IN_RULES[category];
    rules.push({
      id: category,
      category: category,
      regex: builtIn.regex,
      matches: builtIn.matches,
      valid: builtIn.valid,
      keepPrefix: builtIn.keepPrefix === true,
      replacement: defaultReplacement,
      count: 0,
    });
  }
  const customRules = config.rules || [];
  for (let i = 0; i < customRules.length; i++) {
    const rule = customRules[i];
    if (!isObject(rule) || !rule.pattern) continue;
    const id = rule.id || "rule-" + (i + 1);
    let source = rule.pattern;
    let flags = "g";
    if (source.startsWith("(?i)")) {
      source = source.slice(4);
      flags = "gi";
    }
    let regex;
    try {
      regex = new RegExp(source, flags);
    } catch {
      throw new Error('Rule "' + id + '" has an invalid regular expression');
    }
    rules.push({
      id: id,
      category: "custom",
      regex: regex,
      keepPrefix: false,
      replacement: rule.replacement || defaultReplacement,
      explicitReplacement: Boolean(rule.replacement),
      enterprise: true,
      count: 0,
    });
  }
  return rules;
}

function* ruleMatches(text, rule) {
  if (rule.spans) {
    for (const span of rule.spans) {
      const match = [text.slice(span.start, span.end)];
      match.index = span.start;
      yield match;
    }
    return;
  }
  const candidates = rule.matches ? rule.matches(text, rule.replacement) : text.matchAll(rule.regex);
  for (const match of candidates) {
    if (match[0] && (!rule.valid || rule.valid(match[0]))) yield match;
  }
}

function applyRule(text, rule, evidence) {
  let count = 0;
  let unchanged = 0;
  let cursor = 0;
  const parts = [];
  const edits = evidence && evidence.trackChanges ? [] : null;
  let shift = 0;
  for (const match of ruleMatches(text, rule)) {
    const start = match.index + (rule.keepPrefix && match[1] ? match[1].length : 0);
    parts.push(text.slice(cursor, start), rule.replacement);
    cursor = match.index + match[0].length;
    if (evidence) {
      const category = rule.category === "ipv4" || rule.category === "ipv6" ? "ip" : rule.category;
      const source = rule.enterprise ? "custom" : "builtin";
      const location = start + ":" + cursor;
      const key = source + ":" + category + ":" + location;
      evidence.countMatch(
        category, rule.enterprise ? rule.id : "", text.slice(start, cursor),
        evidence.seen.has(key) ? 0 : 1, source, evidence.writable && text.slice(start, cursor) !== rule.replacement ? 1 : 0,
        evidence.path, "", text, start, cursor,
      );
      evidence.seen.add(key);
    }
    if (edits && text.slice(start, cursor) !== rule.replacement) {
      const offset = start + shift;
      shift += rule.replacement.length - (cursor - start);
      edits.push({ start: offset, end: offset + rule.replacement.length, shift });
    }
    count++;
    if (text.slice(start, cursor) === rule.replacement) unchanged++;
  }
  if (!count) return { text: text, count: 0, unchanged: 0 };
  parts.push(text.slice(cursor));
  const output = parts.join("");
  if (edits && edits.length && output !== text) {
    evidence.countMatch("rewrite", evidence.path, text, output, JSON.stringify(edits));
    evidence.seen.clear();
  }
  return { text: output, count, unchanged };
}

// Runs when an instance is saved, so a rule that cannot compile is refused
// there instead of failing every request.
export function validateConfig(config) {
  activeRules(config || {});
}

const AUDIT_MASK = "[REDACTED]";
const AUDIT_CATEGORIES = [...DEFAULT_CATEGORIES, "ipv4"];
const MAX_AUDIT_FINDINGS = 64;
const MAX_INPUT_RANGES = 256;

// Scan the value separately so the label, separator and quotes stay in the
// message. A quoted YAML key may still introduce an unquoted string.
function* labeledPasswords(text, replacement) {
  // A labelled account/password pair puts the secret after the slash.
  // The account and slash are part of the label and remain in the message.
  const label =
    /(?:[账帐賬帳][号號][ \t]*[/／]?[ \t]*密[码碼]|\b(?:username|account)[ \t]*\/[ \t]*password\b)(?:[ \t]*(?:[:=：]|(是)(?!否))[ \t]*|[ \t]+)([^\s/／:：=，。；]+)[ \t]*[/／][ \t]*|(?:\b(?:[a-z][a-z0-9]*_)*(?:password|passwd|pwd)\b|密[码碼])(["'”’]?)[ \t]*[:=：][ \t]*/gi;
  const fieldOption = /^(?:必填|[选選]填|可[选選])[?？]?$/;
  const nonString = /[[{]|(?:null|true|false|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)(?=\s*[,}\]]|\s*$)/y;
  const value = /"(?:\\[^\r\n]|[^"\\\r\n])*"|'(?:\\[^\r\n]|[^'\\\r\n])*'|“[^”\r\n]*”|‘[^’\r\n]*’|(?!["'“‘])(?:(?![&;,](?:\s|$|[\w.-]+=))[^\s，。；])+/y;
  const valueEnd = /$|[\s，。；]|[&;,](?:\s|$|[\w.-]+=)/y;
  let field;
  while ((field = label.exec(text)) !== null) {
    const [, copula, account, keyQuote] = field;
    // A custom marker can contain spaces even where the original password was unquoted.
    if (replacement && text.startsWith(replacement, label.lastIndex)) {
      const end = label.lastIndex + replacement.length;
      valueEnd.lastIndex = end;
      if (valueEnd.test(text)) {
        label.lastIndex = end;
        continue;
      }
    }
    nonString.lastIndex = label.lastIndex;
    if (keyQuote && nonString.test(text)) continue;
    value.lastIndex = label.lastIndex;
    const match = value.exec(text);
    if (!match) continue;
    label.lastIndex = value.lastIndex;
    // “账号密码是必填/选填？” describes the fields themselves.
    if (copula && fieldOption.test(account) && fieldOption.test(match[0])) continue;
    if ("\"'“‘".includes(match[0][0])) {
      match.index++;
      match[0] = match[0].slice(1, -1);
    }
    if (match[0] && match[0] !== AUDIT_MASK && match[0] !== replacement) yield match;
  }
}

// Merge overlapping sensitive ranges in the original text. A recognised
// Bearer prefix stays readable even if another rule matches the whole header.
function maskConversationRanges(text, boundaries, configured) {
  boundaries.sort((a, b) => a.offset - b.offset || a.sensitive - b.sensitive);
  const parts = [];
  let cursor = 0;
  let sensitive = 0;
  let prefixes = 0;
  let masked = false;
  let marker = AUDIT_MASK;
  let explicit = false;
  let maskIndex = -1;
  for (const boundary of boundaries) {
    if (boundary.offset > cursor) {
      const hide = sensitive > 0 && prefixes === 0;
      if (hide && !masked) {
        maskIndex = parts.length;
        parts.push(marker);
      }
      if (!hide) parts.push(text.slice(cursor, boundary.offset));
      cursor = boundary.offset;
      masked = hide;
    }
    if (boundary.sensitive === 1) {
      if (sensitive === 0) {
        marker = boundary.marker;
        explicit = boundary.explicit;
        maskIndex = -1;
        if (configured) masked = false;
      } else if (boundary.explicit && !explicit) {
        // An enterprise rule with its own replacement also governs the
        // overlapping built-in match, e.g. an internal email address.
        explicit = true;
        marker = boundary.marker;
        if (maskIndex >= 0) parts[maskIndex] = marker;
      }
    }
    sensitive += boundary.sensitive;
    prefixes += boundary.prefixes;
  }
  parts.push(text.slice(cursor));
  return parts.join("");
}

// The request, attachment and outbound checks share the selected
// categories. IP address selection covers both address families.
function inspectionRules(enterpriseRules, options, isServerIPv6) {
  const selected = options ? (options.categories || []) : AUDIT_CATEGORIES;
  const ip = selected.includes("ip");
  const replacement = (options && options.replacement) || AUDIT_MASK;
  const categories = ip ? [...selected, "ipv4"] : selected;
  const rules = activeRules({ categories, rules: enterpriseRules, replacement });
  if (ip || !options) rules.unshift({
    id: "ipv6",
    category: "ipv6",
    regex: /(?<![a-z0-9_])(?:[\da-f]{1,4}:|::)[\da-f:.]*[\da-f:](?![a-z0-9_])/gi,
    valid: isServerIPv6,
    replacement,
  });
  const labels = new Map(enterpriseRules.map((rule) => [rule.id, rule.category]));
  for (const rule of rules) if (rule.category === "custom") rule.category = labels.get(rule.id) || "custom";
  return rules;
}

// Used directly by the gateway with the embedded detector. Check every rule
// against the original field, then apply the union of all matching ranges.
export function inspectConversation(body, enterpriseRules, replace, checkMaskedText, isServerIPv6, retainedInputLengths, options, guardFields, matchAllowlist, wantPreview, countRule) {
  const rules = guardFields ? [] : inspectionRules(enterpriseRules, options, isServerIPv6);
  const skipMask = checkMaskedText && (!options || options.replacement === AUDIT_MASK);
  const preview = wantPreview ? [] : undefined;
  const wireLayout = Array.isArray(body.messages) ? (body.system ? "system-messages" : "messages") : Array.isArray(body.contents) ? "contents" : "input";
  const findings = [];
  const changes = [];
  const inputRanges = {};
  const matchedCategories = new Set();
  let remainingRanges = MAX_INPUT_RANGES;
  let omitted = 0;
  const fields = guardFields ? guardFields.map(field => ({
    path: field.path,
    role: field.role,
    text: field.path.slice(1).split("/").reduce((value, key) => value[key], body),
    rules: field.rules || [],
  })) : collectTexts(body);
  for (const field of fields) {
    const text = field.text;
    const boundaries = [];
    const ranges = [];
    // Only captured text prefixes consume range slots or need an omission flag.
    const retainedLength = retainedInputLengths ? retainedInputLengths[field.path] : 0;
    let rangesTruncated = false;
    const countedSpans = countRule ? new Map() : null;
    const embeddedIPv4Ends = new Set();
    const fieldRules = field.rules || rules;
    for (const rule of fieldRules) {
      const category = rule.category;
      const source = rule.spans ? "local_model" : rule.enterprise ? "custom" : "builtin";
      let count = 0;
      let replaced = 0;
      for (const match of ruleMatches(text, rule)) {
        const start = match.index;
        const end = start + match[0].length;
        // The dotted tail of a validated IPv6 address belongs to that address.
        if (rule.category === "ipv6" && match[0].includes(".")) embeddedIPv4Ends.add(end);
        if (rule.category === "ipv4" && embeddedIPv4Ends.has(end)) continue;
        // Outbound inspection can see our own marker. A rule still matches
        // adjacent genuine text, including the same word outside a marker.
        if (skipMask && end - start <= AUDIT_MASK.length) {
          const at = text.lastIndexOf(AUDIT_MASK, start);
          if (at >= 0 && end <= at + AUDIT_MASK.length) continue;
        }
        const prefix = rule.keepPrefix && match[1] ? match[1].length : 0;
        const allowlistType = matchAllowlist ? matchAllowlist(category, text.slice(start + prefix, end)) : "";
        if (preview) {
          preview.push({
            start: start + prefix, end, category, rule: rule.id,
            source,
            allowlist_type: allowlistType,
          });
        }
        if (allowlistType) continue;
        if (countedSpans) {
          const bucket = category === "ipv4" || category === "ipv6" ? "ip" : category;
          const sourceCategory = source + ":" + bucket;
          let spans = countedSpans.get(sourceCategory);
          if (!spans) {
            spans = new Set();
            countedSpans.set(sourceCategory, spans);
          }
          const location = (start + prefix) + ":" + end;
          countRule(bucket, rule.enterprise ? rule.id : "", text.slice(start + prefix, end), spans.has(location) ? 0 : 1, source, replace && text.slice(start + prefix, end) !== rule.replacement ? 1 : 0, field.path, wireLayout, text, start + prefix, end);
          spans.add(location);
        }
        count++;
        if (options && replace && text.slice(start + prefix, end) !== rule.replacement) replaced++;
        if (end <= retainedLength) {
          if (remainingRanges > 0) {
            ranges.push({ start: start + prefix, end, category, rule: rule.id });
            remainingRanges--;
          } else {
            rangesTruncated = true;
          }
        }
        if (!replace) continue;
        boundaries.push({ offset: start, sensitive: 1, prefixes: prefix ? 1 : 0, marker: rule.replacement, explicit: rule.explicitReplacement });
        if (prefix) boundaries.push({ offset: start + prefix, sensitive: 0, prefixes: -1 });
        boundaries.push({ offset: end, sensitive: -1, prefixes: 0 });
      }
      if (!count) continue;
      matchedCategories.add(category);
      // Bound the retained evidence to the same 64 findings as the request
      // plugin API. Continue checking and replacing every subsequent match.
      for (const [action, n] of [["observed", count - replaced], ["replaced", replaced]]) {
        if (!n) continue;
        if (findings.length < MAX_AUDIT_FINDINGS) {
          const finding = { category, rule: rule.id, source: rule.spans ? "astrlink_guard" : source, path: field.path, role: field.role || "", count: n, action };
          findings.push(finding);
        } else omitted++;
      }
    }
    if (ranges.length || rangesTruncated) inputRanges[field.path] = { ranges, ranges_truncated: rangesTruncated };
    if (boundaries.length) {
      const masked = maskConversationRanges(text, boundaries, options);
      if (masked !== text) changes.push({ path: field.path, text: masked });
    }
  }
  return { findings, changes, omitted, preview, inputRanges, matchedCategories: [...matchedCategories] };
}

// redact applies every rule to text and returns the new text and the id of
// the first rule that matched, "" when none did.
function redact(rules, text, tally, countMatch, path) {
  let first = "";
  const evidence = countMatch ? { countMatch, path, seen: new Set(), trackChanges: true, writable: tally === null } : null;
  for (const rule of rules) {
    const applied = applyRule(text, rule, evidence);
    if (applied.count > 0 && first === "") first = rule.id;
    text = applied.text;
    rule.count += applied.count;
    rule.unchanged = (rule.unchanged || 0) + (tally === "unchanged" ? applied.count : applied.unchanged);
    if (tally === "overflow") rule.overflow = (rule.overflow || 0) + applied.count - applied.unchanged;
  }
  return { text: text, ruleId: first };
}

// Documents go by the same rules: text, PDF and DOCX files, as far as the
// host reads them. A text file read whole takes the new text. Any other file
// that holds a match cannot be rewritten: with the check before sending on,
// that rejects the request; off, the file goes as it is and the record says
// it could not be rewritten. Images and files the request only names are
// left alone.
function redactAttachments(rules, finalCheck, effects, countMatch) {
  for (const attachment of utils.attachments()) {
    if (!attachment.ref || attachment.kind !== "document") continue;
    const read = utils.mediaText(attachment.ref);
    if (!read || typeof read.text !== "string") continue;
    const rewritable = attachment.rewritable === true && !read.truncated;
    const redacted = redact(rules, read.text, rewritable ? null : "unchanged", countMatch, attachment.ref);
    if (redacted.ruleId === "") continue;
    if (finalCheck !== "off" && !rewritable) return redacted.ruleId;
    effects.push({ type: "media.text", media: Number(attachment.ref.slice(7, -1)), text: redacted.text });
  }
  return "";
}

// The host takes at most this many json.patch operations from one result.
const MAX_PATCH_OPS = 512;
// A json.patch value must not hold a file reference.
const FILE_REF = /\[media:\d+\]/;
// The body member that holds an array while its file items are moved into
// it.
const SCRATCH = "__request_redact";

// foldedOps returns the operations that write value, already changed, at
// path, as few as it can: a value without files is replaced whole, and
// otherwise the changed members or items below it are written on their own.
// A replace cannot carry a file, so an array held by an object member may
// instead go into the scratch member without its file items, take them back
// by move in their order and then replace the member.
function foldedOps(path, value, changed, inObject) {
  if (value === null || typeof value !== "object" || !FILE_REF.test(JSON.stringify(value))) {
    return [{ op: "replace", path: path, value: value }];
  }
  const isArray = Array.isArray(value);
  const separate = [];
  const fileItemOps = [];
  const fileItems = [];
  const rest = [];
  for (const key of Object.keys(value)) {
    const itemPath = path + "/" + key;
    const ops = changed.has(itemPath) ? foldedOps(itemPath, value[key], changed, !isArray) : [];
    separate.push(...ops);
    if (isArray && FILE_REF.test(JSON.stringify(value[key]))) {
      fileItems.push(Number(key));
      fileItemOps.push(...ops);
    } else if (isArray) {
      rest.push(value[key]);
    }
  }
  if (!isArray || !inObject || fileItems.length + fileItemOps.length + 2 >= separate.length) return separate;
  const merged = [{ op: "add", path: "/" + SCRATCH, value: rest }];
  // Each move takes an item out of the old array, which shifts the later
  // ones down by one.
  fileItems.forEach((index, moved) => merged.push({ op: "move", from: path + "/" + (index - moved), path: "/" + SCRATCH + "/" + index }));
  merged.push({ op: "move", from: "/" + SCRATCH, path: path });
  return merged.concat(fileItemOps);
}

export function ingress(ctx, req) {
  const config = ctx.config || {};
  const rules = activeRules(config);
  if (rules.length === 0) return { action: "continue" };
  const changes = [];
  for (const field of collectTexts(req.body)) {
    const text = redact(rules, field.text, changes.length >= MAX_PATCH_OPS ? "overflow" : null, ctx.countPrivacyMatch, field.path).text;
    if (text !== field.text) changes.push({ path: field.path, text: text });
  }
  let ops = changes.map((change) => ({ op: "replace", path: change.path, value: change.text }));
  // Past the host's limit the changes are written into the body and folded
  // into the members that hold them. A form body takes only replaces of its
  // text fields. When they still do not fit, the request is rejected, or with
  // the check before sending off the first changes are made and the rest
  // goes as it is.
  if (ops.length > MAX_PATCH_OPS) {
    let folded = null;
    if (req.form !== true && !(SCRATCH in req.body)) {
      const changed = new Set();
      for (const change of changes) {
        const keys = change.path.split("/").slice(1);
        let parent = req.body;
        for (let i = 0; i < keys.length - 1; i++) {
          changed.add("/" + keys.slice(0, i + 1).join("/"));
          parent = parent[keys[i]];
        }
        parent[keys[keys.length - 1]] = change.text;
        changed.add(change.path);
      }
      folded = [];
      for (const key of Object.keys(req.body)) {
        if (changed.has("/" + key)) folded.push(...foldedOps("/" + key, req.body[key], changed, true));
      }
    }
    if (folded !== null && folded.length <= MAX_PATCH_OPS) ops = folded;
    else if (config.finalCheck !== "off") {
      const first = rules.find((rule) => rule.count > 0);
      return { action: "reject", code: "sensitive_content", ruleId: first.id, findings: [{rule:first.id, category:first.category, count:first.count}] };
    } else {
      ops = ops.slice(0, MAX_PATCH_OPS);
      for (const rule of rules) rule.unchanged = (rule.unchanged || 0) + (rule.overflow || 0);
    }
  }
  const effects = ops.length > 0 ? [{ type: "json.patch", ops: ops }] : [];
  const ruleId = redactAttachments(rules, config.finalCheck, effects, ctx.countPrivacyMatch);
  const findings = rules.filter((rule) => rule.count > 0).map((rule) => ({ rule: rule.id, category: rule.category, count: rule.count, unchanged: rule.unchanged || 0 }));
  if (ruleId !== "") return { action: "reject", code: "sensitive_content", ruleId, findings };
  return { action: "continue", effects: effects, findings: findings };
}

// The final body may carry text added after ingress, such as a channel's
// parameter override, or come from a channel whose instance never ran at
// ingress.
export function egress(ctx, req) {
  const config = ctx.config || {};
  if (config.finalCheck === "off") return { action: "continue" };
  const rules = activeRules(config);
  for (const field of collectTexts(req.body)) {
    const evidence = ctx.countPrivacyMatch ? { countMatch: ctx.countPrivacyMatch, path: field.path, seen: new Set() } : null;
    for (const rule of rules) {
      const matched = applyRule(field.text, rule, evidence);
      if (matched.count > 0) {
        return { action: "reject", code: "sensitive_content", ruleId: rule.id, findings: [{ rule: rule.id, category: rule.category, count: matched.count }] };
      }
    }
  }
  return { action: "continue" };
}
