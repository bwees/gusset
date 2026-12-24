// Usage: node client.mjs <folder with node_modules> <address of the uploads>. Prints one JSON line for each step.
import { createRequire } from "node:module";
const [folder, endpoint] = process.argv.slice(2);
const tus = createRequire(folder + "/")("tus-js-client");
const print = (step, value) => console.log(JSON.stringify({ step, value }));
const content = Buffer.alloc(5_000_000, "0123456789abcdef");

const upload = (name, options = {}) =>
  new Promise((resolve) => {
    const u = new tus.Upload(options.content ?? content, {
      endpoint: `${endpoint}?name=${name}`,
      chunkSize: 1_000_000,
      retryDelays: [0, 50, 100, 200, 400],
      onSuccess: () => resolve("saved"),
      onError: (error) => resolve(error.originalResponse ? `${error.originalResponse.getStatus()} ${JSON.parse(error.originalResponse.getBody()).code}` : error.message),
      onProgress: (sent) => options.cancelAt && sent >= options.cancelAt && u.abort(true).then(() => resolve("cancelled")),
    });
    u.start();
  });

print("lost connection and restart", await upload("plan"));
print("empty", await upload("empty", { content: Buffer.alloc(0) }));
print("error of the disk", await upload("disk"));
print("refused by Save", await upload("closed"));
print("refused by Start", await upload("a-name-that-is-too-long-for-this-route"));
print("cancelled", await upload("cancelled", { cancelAt: 2_000_000 }));
