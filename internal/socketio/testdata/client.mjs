// Usage: node client.mjs <folder with node_modules> <server URL> <transport>... Prints one JSON line for each step.
import { createRequire } from "node:module";
const [folder, url, ...transports] = process.argv.slice(2);
const { io } = createRequire(folder + "/")("socket.io-client");
const options = { transports, reconnectionDelay: 10, reconnectionDelayMax: 20, forceNew: true };
const as = (user) => io(url, { ...options, extraHeaders: { user } });
const once = (socket, event) => new Promise((resolve) => socket.once(event, (...args) => resolve(args)));
const post = (path) => fetch(url + path, { method: "POST" }).then((r) => r.text());
const print = (step, value) => console.log(JSON.stringify({ step, value }));

const refused = io(url, options);
const [error] = await once(refused, "connect_error");
print("refused", [error.message, refused.active]);

const ann = as("ann");
await once(ann, "connect");
const hello = once(ann, "Hello");
await post("/send");
print("event", await hello);
const lost = once(ann, "disconnect");
const again = once(ann, "connect");
await post("/lose");
print("lost", (await lost)[0].split(" ")[0]); // "transport close", or "transport error" for a poll after the end
await again;
print("again", ann.recovered ?? false);
print("answer", await ann.emitWithAck("Choose", "room"));
if (transports.length > 1 && ann.io.engine.transport.name !== "websocket") await new Promise((resolve) => ann.io.engine.once("upgrade", resolve));
print("transport", ann.io.engine.transport.name);
const ended = once(ann, "disconnect");
await post("/end");
print("ended", [(await ended)[0], ann.active]);

let upgrades = 0;
// Each client loads the counter at each connect. After that, no number can be missing.
const clients = Array.from({ length: 20 }, () => {
  const c = { state: -1, gaps: 0, connects: 0, waiting: [] };
  const socket = as("ann");
  socket.io.on("open", () => socket.io.engine.once("upgrade", () => upgrades++));
  const apply = (n) => {
    if (n > c.state + 1) c.gaps++;
    c.state = Math.max(c.state, n);
  };
  socket.on("connect", async () => {
    c.connects++;
    const turn = c.connects;
    c.waiting = [];
    const n = Number(await post("/state"));
    if (turn !== c.connects) return;
    c.state = Math.max(c.state, n);
    c.waiting.forEach(apply);
    c.waiting = null;
  });
  socket.on("Count", (n) => (c.waiting ? c.waiting.push(n) : apply(n)));
  return c;
});
await new Promise((resolve) => setTimeout(resolve, 200));
await post("/storm");
const final = Number(await post("/state"));
for (let i = 0; i < 100 && clients.some((c) => c.state !== final); i++) await new Promise((resolve) => setTimeout(resolve, 100));
print("storm", { gaps: clients.reduce((n, c) => n + c.gaps, 0), behind: clients.filter((c) => c.state !== final).length });
console.error("connects", clients.reduce((n, c) => n + c.connects, 0), "upgrades", upgrades, "events", final);
process.exit(0);
