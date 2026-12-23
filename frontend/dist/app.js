/* global window, document, localStorage, setTimeout, clearTimeout */
(function () {
  "use strict";

  const $ = (id) => document.getElementById(id);
  const productList = $("productList");
  const summaryText = $("summaryText");
  const checkBtn = $("checkBtn");
  const statusStrip = $("statusStrip");
  const statusIcon = $("statusIcon");
  const statusText = $("statusText");
  const statusExtra = $("statusExtra");
  const themeToggle = $("themeToggle");
  const toastEl = $("toast");
  const setupView = $("setupView");
  const setupProducts = $("setupProducts");
  const setupFinish = $("setupFinish");
  const setupLater = $("setupLater");
  const environmentList = $("environmentList");

  let snapshot = null;
  let pollTimer = null;
  let toastTimer = null;
  let checking = false;
  let choosing = false;
  let managing = false;
  let menuProductId = "";
  let realRenderKey = "";

  const ACTIVE = new Set(["queued", "downloading", "verifying", "staging", "health_check"]);
  const TERMINAL = new Set(["success", "failed", "rolled_back"]);

  const ICONS = {
    brand: '<svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 3 10.2 13.8"/><path d="m21 3-6.5 18-4.3-7.2L3 9.5 21 3Z"/></svg>',
    client: '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M21 3 10.2 13.8"/><path d="m21 3-6.5 18-4.3-7.2L3 9.5 21 3Z"/></svg>',
    voice: '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="3" width="6" height="11" rx="3"/><path d="M5.5 11a6.5 6.5 0 0 0 13 0"/><path d="M12 17.5V21M8.5 21h7"/></svg>',
    map: '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 21s7-5.5 7-11a7 7 0 1 0-14 0c0 5.5 7 11 7 11Z"/><circle cx="12" cy="10" r="2.4"/></svg>',
    check: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="m5 12 4.2 4.2L19 6.6"/></svg>',
    arrowUp: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 18V6"/><path d="m6.5 11.5 5.5-5.5 5.5 5.5"/></svg>',
    info: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M12 11v5"/><path d="M12 7.5h.01"/></svg>',
    warn: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><path d="M12 7v6"/><path d="M12 17h.01"/></svg>',
    refresh: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M20 11a8 8 0 0 0-14.7-4.3L4 8"/><path d="M4 4v4h4"/><path d="M4 13a8 8 0 0 0 14.7 4.3L20 16"/><path d="M20 20v-4h-4"/></svg>'
  };

  function esc(value) {
    return String(value ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }

  function formatBytes(n) {
    n = Number(n || 0);
    if (n >= 1024 * 1024) return (n / (1024 * 1024)).toFixed(1) + " MB";
    if (n >= 1024) return Math.round(n / 1024) + " KB";
    return Math.round(n) + " B";
  }

  function applyTheme(theme) {
    document.documentElement.dataset.theme = theme;
    const dark = theme === "dark";
    themeToggle.title = dark ? "切换至浅色" : "切换至深色";
    themeToggle.setAttribute("aria-label", themeToggle.title);
    themeToggle.setAttribute("aria-pressed", String(dark));
  }

  function initTheme() {
    applyTheme(document.documentElement.dataset.theme === "dark" ? "dark" : "light");
    themeToggle.addEventListener("click", () => {
      const next = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
      applyTheme(next);
      try { localStorage.setItem("xflyupdater-theme", next); } catch (e) {}
    });
  }

  function activeJobOf(snap) {
    if (!snap) return null;
    for (const product of snap.products || []) {
      if (product.job && ACTIVE.has(product.job.state)) return { job: product.job, product };
    }
    return null;
  }

  function latestFinishedJob(snap) {
    if (!snap) return null;
    let best = null;
    for (const product of snap.products || []) {
      const job = product.job;
      if (!job || !TERMINAL.has(job.state)) continue;
      if (!best || String(job.finishedAt || "") > String(best.job.finishedAt || "")) best = { job, product };
    }
    return best;
  }

  function badgeFor(product) {
    const job = product.job;
    const plan = product.plan;
    if (job && ACTIVE.has(job.state)) {
      if (job.usedFallback) return { text: "改用全量", cls: "" };
      if (job.mode === "delta") return { text: "增量更新中", cls: "" };
      return { text: "全量更新中", cls: "" };
    }
    if (job && job.state === "failed") return { text: "更新失败", cls: "is-problem" };
    if (job && job.state === "rolled_back") return { text: "已回退", cls: "is-problem" };
    if (plan) {
      if (plan.repair) return { text: "需要修复", cls: "is-problem" };
      if (plan.mode === "delta") return { text: "可更新 · 增量", cls: "" };
      return { text: "可更新 · 全量", cls: "" };
    }
    return { text: "已是最新", cls: "is-quiet" };
  }

  function metaFor(product) {
    const plan = product.plan;
    const job = product.job;
    if (job && ACTIVE.has(job.state)) {
      let detail = job.stage || "正在更新";
      if (job.state === "downloading" && job.bytesTotal > 0) {
        detail += " · " + formatBytes(job.bytesDone) + " / " + formatBytes(job.bytesTotal);
      }
      return '<span class="version-to">' + esc(detail) + "</span>";
    }
    if (plan) {
      let text = '<span class="version-from">' + esc(product.installedVersion) + '</span>' +
        '<span class="version-arrow" aria-hidden="true">→</span>' +
        '<span class="version-to">' + esc(product.latestVersion) + "</span>";
      if (plan.repair) {
        text += '<span class="meta-dot" aria-hidden="true"></span><span class="meta-saving">完整重装 <strong>' + formatBytes(plan.fullBytes) + "</strong></span>";
      } else if (plan.mode === "delta") {
        text += '<span class="meta-dot" aria-hidden="true"></span><span class="meta-saving">增量 <strong>' + formatBytes(plan.downloadBytes) + "</strong></span>";
      } else {
        text += '<span class="meta-dot" aria-hidden="true"></span><span class="meta-saving">全量 <strong>' + formatBytes(plan.downloadBytes) + "</strong> · 无匹配增量</span>";
      }
      return text;
    }
    return '<span class="version-from">当前</span><span class="version-to">' + esc(product.installedVersion) + "</span>" +
      '<span class="meta-dot" aria-hidden="true"></span><span>已安装并通过校验</span>';
  }

  function productCard(product, globalBusy, anyRunning) {
    const job = product.job;
    const plan = product.plan;
    const active = job && ACTIVE.has(job.state);
    const problem = job && (job.state === "failed" || job.state === "rolled_back");
    const badge = badgeFor(product);
    const icon = ICONS[product.kind] || ICONS.info;
    let actionLabel = "更新";
    if (product.status === "latest") actionLabel = "已是最新";
    else if (plan && plan.repair) actionLabel = "修复";
    if (problem) actionLabel = "重试";
    const isCurrent = product.status === "latest" && !active;
    const launchDisabled = globalBusy || checking || product.running || product.installedVersion === "未安装";
    let launchButton;
    if (product.running) {
      launchButton = '<button class="launch-button is-running" type="button" disabled aria-label="' + esc(product.name) + ' 正在运行"><span class="spinner badge-spinner" aria-hidden="true"></span>运行中</button>';
    } else {
      launchButton = '<button class="launch-button" type="button" data-launch="' + esc(product.id) + '"' + (launchDisabled ? " disabled" : "") + ">启动</button>";
    }
    let button;
    if (isCurrent) {
      button = '<span class="update-button is-current" aria-label="已是最新版本"><svg class="check-mini" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m5 12 4.2 4.2L19 6.6"/></svg>已是最新</span>';
    } else {
      const disabled = active || globalBusy || anyRunning || checking;
      button = '<button class="update-button" type="button" data-update="' + esc(product.id) + '"' + (disabled ? " disabled" : "") + ">" +
        (active ? '<span class="spinner badge-spinner" aria-hidden="true"></span>更新中' : esc(actionLabel)) + "</button>";
    }
    let progress = "";
    if (active) {
      const pct = Math.max(0, Math.min(100, Math.round(Number(job.progress || 0) * 100)));
      const label = job.state === "downloading" ? pct + "%" : job.state === "health_check" ? "自检" : job.state === "staging" ? "校验" : "准备";
      progress = '<div class="progress-row"><div class="progress-track" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="' + pct + '" aria-label="' + esc(product.name) + ' 更新进度"><div class="progress-fill" style="width:' + pct + '%"></div></div><span class="progress-label">' + esc(label) + "</span></div>";
    }
    return '<article class="product' + (active ? " is-active" : "") + (problem ? " is-problem" : "") + '" data-product="' + esc(product.id) + '">' +
      '<div class="product-row">' +
        '<span class="product-icon" aria-hidden="true">' + icon + "</span>" +
        '<div class="product-info">' +
          '<div class="product-heading"><span class="product-name">' + esc(product.name) + '</span><span class="status-badge ' + badge.cls + '">' +
            (active && !job.usedFallback ? '<span class="spinner badge-spinner" aria-hidden="true"></span>' : "") + esc(badge.text) + "</span></div>" +
          '<div class="product-meta">' + metaFor(product) + "</div>" +
        "</div>" + '<div class="card-actions">' + launchButton + button + "</div>" +
      "</div>" + progress + "</article>";
  }

  function render() {
    if (!snapshot) return;
    if (snapshot.mode === "real") {
      renderReal();
      return;
    }
    setupView.hidden = true;
    productList.hidden = false;
    checkBtn.hidden = false;
    document.querySelector(".footer").hidden = false;
    const products = snapshot.products || [];
    const active = activeJobOf(snapshot);
    const anyRunning = products.some((p) => p.running);
    productList.innerHTML = products.map((p) => productCard(p, Boolean(snapshot.busy), anyRunning)).join("");

    if (active) {
      const pct = Math.max(0, Math.min(99, Math.round(Number(active.job.progress || 0) * 100)));
      summaryText.textContent = active.product.name + " · " + pct + "%";
    } else if (checking) {
      summaryText.textContent = "正在检查…";
    } else {
      const count = products.filter((p) => p.plan && p.status !== "latest").length;
      summaryText.textContent = count > 0 ? count + " 项可更新" : "全部已是最新";
    }
    checkBtn.classList.toggle("refreshing", checking);
    checkBtn.disabled = checking || Boolean(snapshot.busy);

    renderStatus(active);
  }

  function setIcon(kind) {
    statusIcon.classList.remove("is-hidden");
    statusIcon.innerHTML = ICONS[kind] || ICONS.info;
  }

  function renderStatus(active) {
    statusStrip.classList.remove("is-active", "is-success", "is-problem");
    statusStrip.hidden = true;
    statusExtra.textContent = "";
    if (active) {
      const job = active.job;
      statusStrip.hidden = false;
      statusStrip.classList.add("is-active");
      statusIcon.classList.add("is-hidden");
      const pct = Math.max(0, Math.min(100, Math.round(Number(job.progress || 0) * 100)));
      let message = job.message || job.stage || "正在更新";
      if (job.state === "downloading") {
        message = job.usedFallback ? "增量不可用，正在改用全量" : (job.stage || "正在下载");
      }
      statusText.textContent = message;
      statusExtra.textContent = pct + "%";
      return;
    }
    if (checking) {
      statusStrip.hidden = false;
      setIcon("info"); statusText.textContent = "正在重新检查本机版本与可用增量…"; return;
    }
    const running = (snapshot.products || []).find((p) => p.running);
    if (running) {
      statusStrip.hidden = false;
      statusStrip.classList.add("is-active");
      statusIcon.classList.add("is-hidden");
      statusText.textContent = running.name + " 正在运行 · 当前版本 " + running.installedVersion;
      statusExtra.textContent = running.pid ? "PID " + running.pid : "";
      return;
    }
    const last = latestFinishedJob(snapshot);
    if (!last) return;
    statusStrip.hidden = false;
    const product = last.product;
    const job = last.job;
    if (job.state === "success") {
      statusStrip.classList.add("is-success");
      setIcon("check");
      statusText.textContent = product.name + " · " + job.message;
      return;
    }
    if (job.state === "rolled_back") {
      statusStrip.classList.add("is-problem");
      setIcon("warn");
      statusText.textContent = product.name + " · " + (job.stage || "已回退") + "：" + (job.message || "");
      return;
    }
    if (job.state === "failed") {
      statusStrip.classList.add("is-problem");
      setIcon("warn");
      statusText.textContent = product.name + " · 更新失败：" + (job.message || "未知错误");
    }
  }

  function toast(message) {
    toastEl.textContent = message;
    toastEl.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { toastEl.hidden = true; }, 3400);
  }

  function errorMessage(err) {
    if (!err) return "操作失败";
    if (typeof err === "string") return err;
    return err.message || String(err);
  }

  function schedulePoll(delay) {
    clearTimeout(pollTimer);
    pollTimer = setTimeout(poll, delay);
  }

  async function poll() {
    try {
      const next = await window.go.main.App.GetSnapshot();
      setSnapshot(next);
    } catch (err) {
      // Keep the last good view; surface the problem only if it persists.
      schedulePoll(800);
    }
  }

  function setSnapshot(next) {
    snapshot = next;
    render();
    if (activeJobOf(snapshot)) schedulePoll(70);
    else if ((snapshot.products || []).some((p) => p.running)) schedulePoll(250);
    else if ((snapshot.environment || []).some((check) => !check.installed)) schedulePoll(1500);
    else clearTimeout(pollTimer);
  }

  async function reload(method) {
    const fn = window.go.main.App[method || "GetSnapshot"];
    if (!fn) throw new Error("本地后台接口不可用");
    return await fn();
  }

  async function manualCheck() {
    if (checking || (snapshot && snapshot.busy)) return;
    checking = true;
    render();
    try {
      setSnapshot(await reload("RefreshChecks"));
    } catch (err) {
      toast(errorMessage(err));
    } finally {
      checking = false;
      render();
    }
  }

  function setupRow(product) {
    const located = product.status === "installed";
    const job = product.job;
    const active = !located && job && ACTIVE.has(job.state);
    const failed = !located && job && job.state === "failed";
    let download = "";
    if (!located) {
      if (active) {
        download = '<button class="update-button setup-download" type="button" disabled><span class="spinner badge-spinner" aria-hidden="true"></span>' + (job.state === "downloading" ? "下载中" : "安装中") + "</button>";
      } else {
        download = '<button class="update-button setup-download" type="button" data-download="' + esc(product.id) + '"' + (choosing ? " disabled" : "") + ">" + (failed ? "重试下载" : "下载安装") + "</button>";
      }
    }
    const state = located ? "已找到 · " + esc(product.installedVersion) : active ? esc(job.stage || "正在安装") : failed ? "安装失败" : "未找到";
    const detail = located ? product.path : active || failed ? (job.message || job.stage || "") : "已有安装请选择目录，尚未安装可下载";
    return '<div class="setup-product' + (located ? " is-found" : "") + '" data-setup-product="' + esc(product.id) + '">' +
      '<span class="product-icon setup-icon" aria-hidden="true">' + (ICONS[product.kind] || ICONS.info) + "</span>" +
      '<div class="setup-info"><div class="setup-name">' + esc(product.name) +
      '<span class="setup-state">' + state + "</span></div>" +
      '<div class="setup-path" title="' + esc(located ? product.path : detail) + '">' + esc(detail) + "</div></div>" +
      '<div class="card-actions">' + download +
      '<button class="launch-button setup-choose" type="button" data-locate="' + esc(product.id) + '"' + (choosing || active ? " disabled" : "") + ">" + (located ? "更改位置" : "选择已有安装") + "</button></div></div>";
  }

  function realCard(product, missingEnvironment) {
    const located = product.status === "installed";
    const icon = ICONS[product.kind] || ICONS.info;
    const job = located ? null : product.job;
    const active = job && ACTIVE.has(job.state);
    const failed = job && job.state === "failed";
    const owned = located && product.ownedByUpdater;
    const locked = choosing || managing;
    const activeLabel = job && job.mode === "reinstall" ? "修复中" : job && job.mode === "update" ? "更新中" : job && job.state === "downloading" ? "下载中" : job && job.state === "verifying" ? "校验中" : "安装中";
    let action;
    if (product.running) {
      action = '<button class="launch-button is-running" type="button" disabled><span class="spinner badge-spinner" aria-hidden="true"></span>运行中</button>';
    } else if (located) {
      action = missingEnvironment
        ? '<button class="launch-button" type="button" disabled title="请先安装缺少的 .NET 运行时">缺少 .NET 8</button>'
        : '<button class="launch-button" type="button" data-launch="' + esc(product.id) + '"' + (locked ? " disabled" : "") + ">启动</button>";
    } else if (active) {
      action = '<button class="update-button locate-button" type="button" disabled><span class="spinner badge-spinner" aria-hidden="true"></span>' + activeLabel + "</button>";
    } else {
      action = '<button class="update-button locate-button" type="button" data-download="' + esc(product.id) + '"' + (locked ? " disabled" : "") + ">" + (failed ? "重试下载" : "下载安装") + "</button>";
    }
    const locate = owned || active ? "" : located
      ? '<button class="update-button locate-button" type="button" data-locate="' + esc(product.id) + '"' + (locked ? " disabled" : "") + ">更改位置</button>"
      : '<button class="launch-button" type="button" data-locate="' + esc(product.id) + '"' + (locked ? " disabled" : "") + ">选择已有安装</button>";
    const menuOpen = owned && menuProductId === product.id;
    const menuDisabled = locked || product.running;
    const moreMenu = owned
      ? '<div class="action-split"><button class="update-button update-split-main" type="button" data-update-real="' + esc(product.id) + '"' + (menuDisabled ? " disabled" : "") + ' title="检查并安装 XVoice 的最新版本">更新</button>' +
        '<button class="update-button update-split-toggle" type="button" data-action-menu="' + esc(product.id) + '"' + (menuDisabled ? " disabled" : "") + ' aria-haspopup="menu" aria-expanded="' + (menuOpen ? "true" : "false") + '" aria-label="更多操作" title="修复、更改位置、卸载"><svg viewBox="0 0 12 12" width="10" height="10" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m2.5 4.5 3.5 3.5 3.5-3.5"/></svg></button>' +
        '<div class="action-menu" role="menu" aria-label="更多操作"' + (menuOpen ? "" : " hidden") + '>' +
          '<button class="action-menu-item" role="menuitem" type="button" data-reinstall="' + esc(product.id) + '"' + (menuDisabled ? " disabled" : "") + '>修复</button>' +
          '<button class="action-menu-item" role="menuitem" type="button" data-locate="' + esc(product.id) + '"' + (menuDisabled ? " disabled" : "") + '>更改位置</button>' +
          '<div class="action-menu-sep" role="separator"></div>' +
          '<button class="action-menu-item is-danger" role="menuitem" type="button" data-uninstall="' + esc(product.id) + '"' + (menuDisabled ? " disabled" : "") + '>卸载</button>' +
        "</div></div>"
      : "";
    const actions = owned ? action + moreMenu : action + locate;
    let progress = "";
    let pct = 0;
    if (active) {
      pct = Math.max(0, Math.min(100, Math.round(Number(job.progress || 0) * 100)));
      progress = '<div class="progress-row"><div class="progress-track" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="' + pct + '" aria-label="XVoice 安装进度"><div class="progress-fill" style="width:' + pct + '%"></div></div><span class="progress-label">' + (job.state === "downloading" ? pct + "%" : esc(job.stage || "处理中")) + "</span></div>";
    }
    const pathLabel = '<span class="real-path" title="' + esc(product.path) + '">' + esc(product.path) + "</span>";
    let meta = located
      ? '<span class="version-from">当前</span><span class="version-to">' + esc(product.installedVersion) + '</span><span class="meta-dot" aria-hidden="true"></span>' + pathLabel + (owned ? '<span class="meta-dot" aria-hidden="true"></span><span class="owned-label">由 XFlyUpdater 安装</span>' : "")
      : active
        ? '<span class="version-from">' + esc(job.message || job.stage || "正在安装") + "</span>" + (job.state === "downloading" ? '<span class="meta-dot" aria-hidden="true"></span><span class="meta-saving">' + esc(formatBytes(job.bytesDone || 0)) + " / " + esc(formatBytes(job.bytesTotal || 0)) + "</span>" : "")
        : failed
          ? '<span class="version-from is-error-copy">' + esc(job.message || "安装失败，可重试") + "</span>"
          : '<span class="version-from">还没有 ' + esc(product.name) + "，可以下载安装或选择已有安装</span>";
    const badge = product.running ? "运行中" : located ? "已安装" : active ? activeLabel : failed ? "安装失败" : "未找到";
    return '<article class="product real-product" data-product="' + esc(product.id) + '"><div class="product-row">' +
      '<span class="product-icon" aria-hidden="true">' + icon + "</span>" +
      '<div class="product-info"><div class="product-heading"><span class="product-name">' + esc(product.name) + "</span>" +
      '<span class="status-badge' + (failed ? " is-problem" : located || active ? "" : " is-quiet") + '">' + (active && job.state === "downloading" ? '<span class="spinner badge-spinner" aria-hidden="true"></span>' : "") + esc(badge) + "</span></div>" +
      '<div class="product-meta">' + meta + '</div></div><div class="card-actions">' + actions + "</div></div>" + progress + "</article>";
  }

  function renderReal() {
    const products = snapshot.products || [];
    statusExtra.textContent = "";
    const environment = snapshot.environment || [];
    const missingEnvironment = environment.filter((check) => !check.installed);
    environmentList.hidden = missingEnvironment.length === 0;
    environmentList.innerHTML = missingEnvironment.map((check) =>
      '<div class="environment-card"><span class="environment-icon" aria-hidden="true">!</span>' +
      '<div class="environment-info"><div class="environment-title">缺少运行环境：' + esc(check.name) + "</div>" +
      '<div class="environment-detail">' + esc(check.detail) + "</div></div>" +
      '<button class="environment-action" type="button" data-install-dotnet>获取 .NET 8</button></div>'
    ).join("");
    const located = products.filter((p) => p.status === "installed").length;
    const setup = Boolean(snapshot.setupRequired);
    const activeJob = activeJobOf(snapshot);
    const activeInstall = products.some((p) => p.job && ACTIVE.has(p.job.state));
    const viewKey = JSON.stringify({
      setup, checking, choosing, managing, menuProductId,
      environment: environment.map((check) => [check.id, check.installed, check.installedVersion || ""]),
      products: products.map((p) => [p.id, p.status, p.running, p.installedVersion, p.path || "", p.job ? p.job.state : "", p.job ? p.job.stage : "", p.job ? p.job.message : ""]),
    });
    const rebuild = viewKey !== realRenderKey;
    document.querySelector(".footer").hidden = true;
    setupView.hidden = !setup;
    productList.hidden = setup;
    checkBtn.hidden = setup;
    summaryText.textContent = checking ? "正在扫描…" : (located ? located + " / " + products.length + " 个已定位" : "尚未定位软件");
    checkBtn.classList.toggle("refreshing", checking);
    checkBtn.disabled = checking || choosing || activeInstall;
    if (rebuild) {
      realRenderKey = viewKey;
      if (setup) setupProducts.innerHTML = products.map(setupRow).join("");
      else productList.innerHTML = products.map((p) => realCard(p, missingEnvironment.length > 0)).join("");
    }
    if (setup) {
      setupFinish.disabled = choosing || checking || activeInstall;
      setupLater.disabled = choosing || checking || activeInstall;
    }
    if (activeJob) {
      const job = activeJob.job;
      statusStrip.hidden = false;
      statusStrip.classList.remove("is-success", "is-problem");
      statusStrip.classList.add("is-active");
      statusIcon.classList.add("is-hidden");
      const pct = Math.max(0, Math.min(100, Math.round(Number(job.progress || 0) * 100)));
      // Patch live progress in-place. Replacing innerHTML every poll would
      // recreate the spinner node and restart its CSS animation, making the
      // indicator look frozen while the background work is still progressing.
      const fill = productList.querySelector(".real-product .progress-fill");
      if (fill) {
        fill.style.width = pct + "%";
        fill.parentElement.setAttribute("aria-valuenow", String(pct));
      }
      const progressLabel = productList.querySelector(".real-product .progress-label");
      if (progressLabel) progressLabel.textContent = job.state === "downloading" ? pct + "%" : (job.stage || "处理中");
      if (job.state === "downloading") {
        const bytesLabel = productList.querySelector(".real-product .meta-saving");
        if (bytesLabel) bytesLabel.textContent = formatBytes(job.bytesDone || 0) + " / " + formatBytes(job.bytesTotal || 0);
      }
      statusText.textContent = job.message || job.stage || "正在安装 XVoice";
      statusExtra.textContent = job.state === "downloading" ? pct + "%" : (job.stage || "");
      return;
    }
    const running = products.find((p) => p.running);
    if (running) {
      statusStrip.hidden = false;
      statusStrip.classList.remove("is-success", "is-problem");
      statusStrip.classList.add("is-active");
      statusIcon.classList.add("is-hidden");
      statusText.textContent = running.name + " 正在运行 · 当前版本 " + running.installedVersion;
      statusExtra.textContent = running.pid ? "PID " + running.pid : "";
      return;
    }
    const finished = !setup ? products.find((p) => p.job && !ACTIVE.has(p.job.state)) : null;
    if (finished) {
      statusStrip.hidden = false;
      if (finished.job.state === "success") {
        statusStrip.classList.add("is-success");
        setIcon("check");
        statusText.textContent = finished.name + " · " + (finished.job.message || "安装完成");
      } else {
        statusStrip.classList.add("is-problem");
        setIcon("warn");
        statusText.textContent = finished.name + " · " + (finished.job.message || "安装失败");
      }
    } else {
      statusStrip.hidden = true;
    }
  }

  async function updateRealProduct(productId, button) {
    if (managing || choosing || checking || !snapshot || snapshot.mode !== "real") return;
    if ((snapshot.products || []).some((p) => p.job && ACTIVE.has(p.job.state))) return;
    menuProductId = "";
    managing = true;
    if (button) button.disabled = true;
    render();
    try {
      const next = await window.go.main.App.UpdateProduct(productId);
      if (next) {
        setSnapshot(next);
        if (activeJobOf(next)) schedulePoll(70);
      }
    } catch (err) {
      toast(errorMessage(err));
      poll();
    } finally {
      managing = false;
      if (snapshot) render();
    }
  }

  async function reinstallProduct(productId, button) {
    if (managing || choosing || checking || !snapshot || snapshot.mode !== "real") return;
    if ((snapshot.products || []).some((p) => p.job && ACTIVE.has(p.job.state))) return;
    menuProductId = "";
    managing = true;
    if (button) button.disabled = true;
    render();
    try {
      const next = await window.go.main.App.ReinstallProduct(productId);
      if (next) {
        setSnapshot(next);
        if (activeJobOf(next)) schedulePoll(70);
      }
    } catch (err) {
      toast(errorMessage(err));
      poll();
    } finally {
      managing = false;
      if (snapshot) render();
    }
  }

  async function uninstallProduct(productId, button) {
    if (managing || choosing || checking || !snapshot || snapshot.mode !== "real") return;
    if ((snapshot.products || []).some((p) => p.running || (p.job && ACTIVE.has(p.job.state)))) return;
    menuProductId = "";
    managing = true;
    if (button) button.disabled = true;
    render();
    try {
      const before = (snapshot.products || []).find((p) => p.id === productId);
      const next = await window.go.main.App.UninstallProduct(productId);
      if (next) {
        setSnapshot(next);
        const after = (next.products || []).find((p) => p.id === productId);
        if (before && before.ownedByUpdater && after && after.status !== "installed" && !after.job) toast(before.name + " 已卸载");
      }
    } catch (err) {
      toast(errorMessage(err));
      poll();
    } finally {
      managing = false;
      if (snapshot) render();
    }
  }

  async function startDownloadInstall(productId, button) {
    if (choosing || managing || !snapshot || snapshot.mode !== "real") return;
    if ((snapshot.products || []).some((p) => p.job && ACTIVE.has(p.job.state))) return;
    choosing = true;
    if (button) button.disabled = true;
    try {
      const next = await window.go.main.App.DownloadAndInstallProduct(productId);
      if (next) {
        setSnapshot(next);
        if (activeJobOf(next)) schedulePoll(80);
      }
    } catch (err) {
      toast(errorMessage(err));
      poll();
    } finally {
      choosing = false;
      if (snapshot) render();
    }
  }

  async function chooseLocation(productId, button) {
    if (choosing || !snapshot || snapshot.mode !== "real") return;
    menuProductId = "";
    choosing = true;
    if (button) button.disabled = true;
    try {
      const next = await window.go.main.App.ChooseProductLocation(productId);
      if (next) setSnapshot(next);
    } catch (err) {
      toast(errorMessage(err));
    } finally {
      choosing = false;
      if (snapshot) render();
    }
  }

  async function finishSetup() {
    if (choosing || !snapshot) return;
    choosing = true;
    render();
    try {
      setSnapshot(await window.go.main.App.CompleteSetup());
    } catch (err) {
      toast(errorMessage(err));
    } finally {
      choosing = false;
      if (snapshot) render();
    }
  }

  async function startUpdate(productId, button) {
    if (!snapshot || snapshot.busy || (snapshot.products || []).some((p) => p.running)) return;
    if (button) button.disabled = true;
    try {
      const next = await window.go.main.App.StartUpdate(productId);
      setSnapshot(next);
      schedulePoll(60);
    } catch (err) {
      toast(errorMessage(err));
      poll();
    }
  }

  async function launchProduct(productId, button) {
    if (!snapshot || snapshot.busy || checking) return;
    if (button) button.disabled = true;
    try {
      const next = await window.go.main.App.LaunchProduct(productId);
      setSnapshot(next);
      if ((next.products || []).some((p) => p.running)) schedulePoll(250);
    } catch (err) {
      toast(errorMessage(err));
      poll();
    }
  }

  async function openDotNetDownload(button) {
    if (button) button.disabled = true;
    try {
      await window.go.main.App.OpenDotNetDownload();
    } catch (err) {
      toast(errorMessage(err));
      if (button) button.disabled = false;
    }
  }

  function bindEvents() {
    environmentList.addEventListener("click", (event) => {
      const button = event.target.closest("[data-install-dotnet]");
      if (button && !button.disabled) openDotNetDownload(button);
    });
    productList.addEventListener("click", (event) => {
      const menuToggle = event.target.closest("[data-action-menu]");
      if (menuToggle && !menuToggle.disabled) {
        const id = menuToggle.getAttribute("data-action-menu");
        menuProductId = menuProductId === id ? "" : id;
        render();
        return;
      }
      const update = event.target.closest("[data-update-real]");
      if (update && !update.disabled) {
        updateRealProduct(update.getAttribute("data-update-real"), update);
        return;
      }
      const reinstall = event.target.closest("[data-reinstall]");
      if (reinstall && !reinstall.disabled) {
        reinstallProduct(reinstall.getAttribute("data-reinstall"), reinstall);
        return;
      }
      const uninstall = event.target.closest("[data-uninstall]");
      if (uninstall && !uninstall.disabled) {
        uninstallProduct(uninstall.getAttribute("data-uninstall"), uninstall);
        return;
      }
      const download = event.target.closest("[data-download]");
      if (download && !download.disabled) {
        startDownloadInstall(download.getAttribute("data-download"), download);
        return;
      }
      const locate = event.target.closest("[data-locate]");
      if (locate && !locate.disabled) {
        chooseLocation(locate.getAttribute("data-locate"), locate);
        return;
      }
      const launch = event.target.closest("[data-launch]");
      if (launch && !launch.disabled) {
        launchProduct(launch.getAttribute("data-launch"), launch);
        return;
      }
      const button = event.target.closest("[data-update]");
      if (!button || button.disabled) return;
      startUpdate(button.getAttribute("data-update"), button);
    });
    setupProducts.addEventListener("click", (event) => {
      const download = event.target.closest("[data-download]");
      if (download && !download.disabled) {
        startDownloadInstall(download.getAttribute("data-download"), download);
        return;
      }
      const locate = event.target.closest("[data-locate]");
      if (locate && !locate.disabled) chooseLocation(locate.getAttribute("data-locate"), locate);
    });
    setupLater.addEventListener("click", finishSetup);
    setupFinish.addEventListener("click", finishSetup);
    checkBtn.addEventListener("click", manualCheck);
    $("minBtn").addEventListener("click", () => window.go.main.App.Minimise());
    $("closeBtn").addEventListener("click", () => window.go.main.App.Close());
    document.addEventListener("click", (event) => {
      if (!menuProductId || event.target.closest(".action-split")) return;
      menuProductId = "";
      if (snapshot) render();
    });
    document.addEventListener("keydown", (event) => {
      if (event.key !== "Escape" || !menuProductId) return;
      menuProductId = "";
      if (snapshot) render();
    });
  }

  async function boot() {
    initTheme();
    bindEvents();
    try {
      setSnapshot(await reload("GetSnapshot"));
    } catch (err) {
      productList.innerHTML = '<div class="status-strip is-problem"><span class="status-icon">!</span><span>无法启动本地更新引擎：' + esc(errorMessage(err)) + "</span></div>";
      summaryText.textContent = "启动失败";
      statusText.textContent = "请检查程序旁的 data 目录是否可写";
    }
  }

  window.addEventListener("beforeunload", () => clearTimeout(pollTimer));
  document.addEventListener("DOMContentLoaded", boot);
})();
