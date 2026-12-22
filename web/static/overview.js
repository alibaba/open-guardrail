// The dashboard reads a bounded snapshot, never the mutating Run list or reports.
(() => {
  const el = id => document.getElementById(id);
  const content = el("overview-content"), message = el("overview-message");
  const refresh = el("overview-refresh");
  let generation = 0, snapshot = null, notice = "", batch = true;

  function node(tag, value, style = "") {
    const item = document.createElement(tag);
    item.className = style;
    if (value != null) item.textContent = value;
    return item;
  }
  function link(label, path) {
    const a = node("a", label);
    a.href = "#/" + path;
    return a;
  }
  function panel(title) {
    const section = node("section", null, "ov-panel");
    section.append(node("h2", t(title)));
    return section;
  }
  function command(title, description, value) {
    const block = node("div", null, "ov-command");
    const line = node("div", null, "ov-code");
    const button = node("button", t("overviewCopy"), "secondary");
    button.type = "button";
    button.setAttribute("aria-label", t("overviewCopy") + " · " + title);
    const status = node("small");
    status.setAttribute("role", "status");
    button.onclick = async () => {
      try {
        await navigator.clipboard.writeText(value);
        status.textContent = t("overviewCopied");
      } catch { status.textContent = t("overviewManual"); }
    };
    line.append(node("code", value), button);
    block.append(node("strong", title), node("p", t(description)), line, status);
    return block;
  }
  function onboarding() {
    const intro = panel("overviewStart");
    intro.classList.add("ov-intro");
    intro.append(node("p", t("overviewIntro")));
    const picker = node("div", null, "ov-picker");
    const preview = node("div", null, "ov-preview");
    const example = node("div");
    const choices = ["overviewBatch", "overviewClean"].map((key, i) => {
      const b = node("button", t(key), "secondary");
      b.type = "button";
      b.onclick = () => { batch = i === 0; update(); };
      picker.append(b);
      return b;
    });
    function update() {
      choices.forEach((b, i) => b.setAttribute("aria-pressed", String(batch === (i === 0))));
      preview.replaceChildren(node("small", t("overviewPreview")), node("strong", "BLOCKED  /  DENY"),
        node("p", t(batch ? "overviewBatchText" : "overviewCleanText")));
      example.replaceChildren(command(t(batch ? "overviewBatch" : "overviewClean"), "overviewDemo",
        batch ? "python3 examples/agent-demo/first_batch.py start --console" : "python3 examples/cleanup-demo/demo.py"));
    }
    preview.setAttribute("aria-live", "polite");
    update();
    intro.append(picker, preview, example);
    const tools = panel("overviewConnect");
    tools.append(command("CLI", "overviewCLI", "guardrailctl --server http://127.0.0.1:8080 status"),
      command("MCP", "overviewMCP", "guardrailctl mcp --tool promote_artifact --spec ./examples/policies/artifact-check.yaml -- /absolute/path/to/artifact-mcp"));
    const grid = node("div", null, "ov-grid");
    grid.append(intro, tools);
    content.append(grid);
  }

  function risk(run, now) {
    if (run.status === "EXPIRED" || (run.status === "OPEN" && run.deadlineAt * 1000 <= now)) return "overviewTimeout";
    if (run.result === "BLOCKED") return "overviewBlocked";
    if (run.result === "UNKNOWN") return "overviewUnknown";
    return run.decision === "DENY" ? "overviewDenied" : "";
  }
  function summarize(page, now) {
    const today = new Date(now);
    // Calendar boundaries, not 24-hour offsets, also cover local DST changes.
    const days = Array.from({length: 7}, (_, i) => ({
      date: new Date(today.getFullYear(), today.getMonth(), today.getDate() + i - 6), runs: [],
    }));
    const scenes = new Map(), risks = [];
    for (const run of page.items) {
      const time = run.createdAt * 1000;
      if (time > now || time < days[0].date) continue;
      const day = days.findLast(d => time >= d.date);
      day.runs.push(run);
      const scene = scenes.get(run.sceneKey) || {key: run.sceneKey, total: 0, risks: 0};
      scene.total++;
      const reason = risk(run, now);
      if (reason) {
        scene.risks++;
        risks.push({run, reason});
      }
      scenes.set(run.sceneKey, scene);
    }
    return {days, risks, scenes: [...scenes.values()].sort((a,b) => b.risks - a.risks || b.total - a.total)};
  }

  function distribution(title, runs, field, values, fallback) {
    const section = panel(title);
    const line = node("div", null, "ov-distribution");
    for (const key of [...values, fallback]) {
      const count = runs.filter(run => key === fallback ? !values.includes(run[field]) : run[field] === key).length;
      if (!count && key === fallback) continue;
      const part = node("div");
      part.dataset.kind = key;
      part.append(node("strong", count), node("small", key === fallback ? t(key) : key));
      line.append(part);
    }
    section.append(line);
    return section;
  }

  function dashboard(page, now) {
    const {days, risks, scenes} = summarize(page, now);
    const today = days[6].runs;
    const stamp = new Date(now).toLocaleString(language);
    content.append(node("p", t("overviewZone") + Intl.DateTimeFormat().resolvedOptions().timeZone + " · " + stamp, "ov-scope"));
    if (page.more) content.append(node("p", t("overviewPartial"), "ov-warning"));
    if (!page.items.length) { content.append(node("p", t("overviewNoVisible"))); return; }
    const metrics = node("div", null, "ov-metrics");
    const volume = panel("overviewToday");
    const oldest = page.items.at(-1).createdAt * 1000;
    const uncovered = i => page.more && i < 6 && days[i+1].date <= oldest;
    const count = (d,i) => uncovered(i) ? "—" : d.runs.length + (page.more && d.date <= oldest ? "+" : "");
    volume.append(node("strong", count(days[6],6)), link(t("overviewAll"), "runs"));
    metrics.append(volume, distribution("overviewDecisions", today, "decision", ["ALLOW","DENY"], "overviewPending"),
      distribution("overviewResults", today, "result", ["PASS","BLOCKED","UNKNOWN"], "overviewUnset"));
    const trend = panel("overviewTrend");
    const plot = node("div", null, "ov-plot");
    const max = Math.max(1, ...days.map(day => day.runs.length));
    days.forEach((d, i) => {
      const point = node("div");
      const bar = node("progress");
      bar.max = max;
      bar.value = d.runs.length;
      bar.setAttribute("aria-hidden", "true");
      point.append(node("strong", count(d,i)), bar, node("small", (d.date.getMonth()+1) + "/" + d.date.getDate()));
      plot.append(point);
    });
    trend.append(plot);
    const alerts = panel("overviewRisk");
    alerts.classList.add("ov-alerts");
    for (const {run, reason} of risks.slice(0,5)) {
      const row = link("", "runs/" + encodeURIComponent(run.id));
      row.className = "ov-row";
      const label = node("span");
      label.append(node("strong", run.sceneKey + " · " + run.id.slice(-6)), node("small", new Date(run.createdAt*1000).toLocaleString(language)));
      const verdict = run.result && run.decision ? run.result + " / " + run.decision : "";
      const badge = node("span", t(reason), "ov-risk");
      if (verdict) badge.append(node("small", verdict));
      row.append(label, badge, node("b", "→"));
      alerts.append(row);
    }
    if (!risks.length) alerts.append(node("p", t("overviewNone")));
    const byScene = panel("overviewScenes");
    const extra = node("details");
    extra.append(node("summary", t("overviewMore")));
    for (const [i, scene] of scenes.entries()) {
      const row = link("", "runs?sceneKey=" + encodeURIComponent(scene.key));
      row.className = "ov-row";
      row.append(node("strong", scene.key), node("span", t("overviewCheckCount") + " " + scene.total),
        node("span", t("overviewRiskCount") + " " + scene.risks, scene.risks ? "ov-risk" : ""));
      (i < 5 ? byScene : extra).append(row);
    }
    if (scenes.length > 5) byScene.append(extra);
    if (!scenes.length) byScene.append(node("p", t("overviewNoScenes")));
    const grid = node("div", null, "ov-grid");
    const left = node("div", null, "ov-column");
    left.append(trend, byScene);
    grid.append(alerts, left);
    content.append(metrics, grid);
  }

  function render() {
    content.replaceChildren();
    message.textContent = notice ? t(notice) : "";
    if (!snapshot) return;
    const {page, now} = snapshot;
    if (!page.items.length && !page.more) onboarding();
    else dashboard(page, now);
  }
  async function show() {
    const current = ++generation;
    snapshot = null; notice = "overviewWait"; refresh.disabled = true;
    render();
    try {
      const page = await api("/console/overview.json");
      if (current !== generation) return;
      if (!Array.isArray(page.items) || typeof page.more !== "boolean" ||
          page.items.some(r => !Number.isSafeInteger(r.createdAt) || !r.id || !r.sceneKey)) throw Error();
      snapshot = {page, now: Date.now()}; notice = "";
    } catch {
      if (current !== generation) return;
      notice = "overviewError";
    }
    refresh.disabled = false;
    render();
  }
  refresh.onclick = show;
  window.OverviewUI = {show, leave() { generation++; snapshot = null; content.replaceChildren(); },
    refreshLanguage() { if (!el("overview-view").hidden) render(); }};
})();
