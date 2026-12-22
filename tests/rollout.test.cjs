const test = require("node:test");
const assert = require("node:assert/strict");
const src = require("node:fs").readFileSync(require.resolve("../web/static/rollout.js"));
const ui = import("data:text/javascript;base64," + src.toString("base64"));
test("approval requires a live, valid update or rollback", async () => {
  const {decision} = await ui;
  const op = {state:"waiting", action:"update", id:"a".repeat(32), sha256:"b".repeat(64), expires:new Date(5000).toISOString()};
  assert.ok(decision(op, 4999));
  assert.ok(decision({...op, action:"rollback"}, 4999));
  assert.equal(decision(op, 5000), false);
  for (const bad of [{action:"install"}, {state:"cancelled"}, {id:""}, {sha256:"!"}, {expires:"invalid"}]) {
    assert.equal(decision({...op,...bad}, 4999), false);
  }
});
test("deployment progress distinguishes draining from completed", async () => {
  const {stepFor} = await ui;
  assert.equal(stepFor({state:"waiting"}, "idle"), 1);
  assert.equal(stepFor(undefined, "checking"), 2);
  assert.equal(stepFor({state:"completed"}, "draining"), 3);
  assert.equal(stepFor({state:"completed"}, "idle"), 4);
  assert.equal(stepFor({state:"restored"}, "failed"), 0);
});
