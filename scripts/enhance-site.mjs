// Use relative links so the documentation also works from a local directory.
import fs from "node:fs";
import path from "node:path";

const dir = process.argv[2];
const { navigation } = JSON.parse(fs.readFileSync("docs.json"));
const first = new Map(navigation.groups.map(group => [group.group, group.pages[0] + ".html"]));
for (const file of fs.readdirSync(dir, { recursive: true })) {
  if (!file.endsWith(".html")) continue;
  const target = path.join(dir, file);
  let html = fs.readFileSync(target, "utf8");
  html = html.replace(/<a href="">([^<]*)<\/a>/g, (_, label) => {
    const dest = first.get(label);
    if (!dest || dest === file || file === "index.html") return label;
    return `<a href="${path.relative(path.dirname(file), dest)}">${label}</a>`;
  });
  fs.writeFileSync(target, html);
}
