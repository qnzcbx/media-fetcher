import assert from "node:assert/strict";
import { createServer } from "vite";

const vite = await createServer({ root: "frontend", server: { middlewareMode: true, ws: false } });
try {
  const { createDownloads, progressPercent } = await vite.ssrLoadModule("/src/composables/useDownloads.ts");
  let latest;
  let refuse = true;
  const api = {
    validateDirectory: async (path) => path || "C:\\Downloads",
    start: async (params) => {
      assert.equal(params.OutputDir, "C:\\Downloads");
      latest = params.TaskID;
      if (refuse) throw new Error("拒绝启动");
    },
    cancel: async () => {},
    history: async () => [],
  };
  const state = createDownloads(api);
  const media = { siteId: "lofter", title: "图片", images: [1, 2, 3].map((index) => ({ index, url: String(index) })) };
  const params = { URL: "https://example.lofter.com/post/abc_def", AccountID: "", OutputDir: "", VideoID: -1, AudioID: -1, VideoCodec: "", SelectedImage: [1, 2] };
  const event = (stage, itemId = "", taskId = latest, extra = {}) => ({ taskId, itemId, stage, downloaded: 0, total: -1, message: "", finalPath: "", ...extra });

  assert.equal(await state.doDownload(params, media, {}), false);
  assert.equal(state.isDownloading.value, false);
  assert.equal(state.cards.value.length, 0);
  assert.equal(state.error.value, "拒绝启动");
  refuse = false;

  assert.equal(await state.doDownload(params, media, {}), true);
  assert.equal(state.cards.value[0].retry.OutputDir, "C:\\Downloads");
  params.OutputDir = "C:\\Changed";
  assert.equal(state.cards.value[0].retry.OutputDir, "C:\\Downloads");
  params.OutputDir = "";
  const first = latest;
  assert.deepEqual(state.cards.value.map((card) => card.resourceId), [1, 2]);
  state.handleProgress(event("images", "1"));
  assert.equal(progressPercent(state.cards.value[0].progress), undefined);
  assert.equal(progressPercent(event("muxing", "1", latest, { total: 20, downloaded: 20 })), undefined);
  assert.equal(progressPercent(event("images", "1", latest, { total: 20, downloaded: 10 })), 50);
  state.handleProgress(event("done", "1", latest, { record: { ...state.cards.value[0], status: "done", finalPath: "one.png" } }));
  state.handleProgress(event("item-error", "2"));
  state.handleProgress(event("partial", "", latest, { result: { succeeded: 1, failed: 1, pending: 0, historyWarnings: 0 } }));
  assert.deepEqual(state.cards.value.map((card) => card.status), ["done", "failed"]);

  assert.equal(await state.doDownload({ ...params, SelectedImage: [3] }, media, {}), true);
  state.handleProgress(event("cancelled", "", first));
  assert.equal(state.isDownloading.value, true);
  await state.doCancel(latest);
  state.handleProgress(event("cancelling"));
  assert.equal(state.cards.value[0].status, "cancelling");
  assert.equal(state.isDownloading.value, true);
  state.handleProgress(event("cancelled"));
  assert.equal(state.isDownloading.value, false);
  assert.deepEqual(state.cards.value.map((card) => card.status), ["cancelled", "done", "failed"]);

  let fast;
  fast = createDownloads({ ...api, start: async (request) => {
    fast.handleProgress(event("cancelled", "", request.TaskID));
  } });
  assert.equal(await fast.doDownload({ ...params, SelectedImage: [1] }, media, {}), true);
  assert.equal(fast.isDownloading.value, false);
  assert.equal(fast.cards.value[0].status, "cancelled");

  let twitterRequest;
  const twitter = createDownloads({ ...api, start: async (request) => { twitterRequest = request; } });
  const twitterMedia = ["200", "201"].map(MediaID => ({ PostID: "100", MediaID, StreamKey: `100:${MediaID}:http-500` }));
  const tweet = {
    siteId: "twitter", mediaItems: twitterMedia.map(({ MediaID, PostID, StreamKey }) => ({
      id: MediaID, postId: PostID, title: MediaID, progressiveStreams: [{ id: 0, stream_key: StreamKey }],
    })),
  };
  assert.equal(await twitter.doDownload({ ...params, MediaSelections: twitterMedia }, tweet, {}), true);
  const twitterTask = twitterRequest.TaskID;
  assert.deepEqual(twitter.cards.value.map(card => card.id), [`${twitterTask}-200`, `${twitterTask}-201`]);
  twitter.handleProgress(event("done", "200", twitterTask, { record: { ...twitter.cards.value[0], status: "done" } }));
  twitter.handleProgress(event("item-error", "201", twitterTask));
  twitter.handleProgress(event("partial", "", twitterTask, { result: { succeeded: 1, failed: 1, pending: 0, historyWarnings: 0 } }));
  await twitter.act(twitter.cards.value[1], "retry");
  assert.deepEqual(twitterRequest.MediaSelections, [twitterMedia[1]]);
  assert.deepEqual(twitter.cards.value.map(card => card.status), ["queued", "done"]);

  let archiveRequest;
  const archive = createDownloads({ ...api, start: async request => { archiveRequest = request; } });
  const anthology = { siteId: "lofter", title: "测试合集", lofterCollection: { works: [
    { id: "19", title: "上篇" }, { id: "8", title: "下篇" },
  ] } };
  const archiveParams = { ...params, Mode: "archive", SelectedImage: [], LofterArchive: { Format: "md", Merge: false, WorkIDs: ["19", "8"] } };
  assert.equal(await archive.doDownload(archiveParams, anthology, {}), true);
  const archiveTask = archiveRequest.TaskID;
  assert.deepEqual(archive.cards.value.map(card => card.id), [`${archiveTask}-19`, `${archiveTask}-8`]);
  assert.deepEqual(archive.cards.value.map(card => card.kind), ["document", "document"]);
  archive.handleProgress(event("done", "19", archiveTask, { record: { ...archive.cards.value[0], status: "done" } }));
  archive.handleProgress(event("item-error", "8", archiveTask));
  archive.handleProgress(event("partial", "", archiveTask, { message: "历史记录保存失败" }));
  assert.equal(archive.error.value, "历史记录保存失败");
  await archive.act(archive.cards.value[1], "retry");
  assert.deepEqual(archiveRequest.LofterArchive.WorkIDs, ["8"]);
  assert.deepEqual(archive.cards.value.map(card => card.status), ["queued", "done"]);

  const pictures = createDownloads({ ...api, start: async request => { archiveRequest = request; } });
  assert.equal(await pictures.doDownload({
    ...archiveParams, LofterArchive: { Format: "images", Merge: false, WorkIDs: ["19", "8"] },
  }, anthology, {}), true);
  const picturesTask = archiveRequest.TaskID;
  pictures.handleProgress(event("item-skipped", "19", picturesTask));
  assert.deepEqual(pictures.cards.value.map(card => card.itemId), ["8"]);
  pictures.handleProgress(event("done", "8", picturesTask, { record: { ...pictures.cards.value[0], status: "done" } }));
  pictures.handleProgress(event("finished", "", picturesTask));
  assert.deepEqual(pictures.cards.value.map(card => card.status), ["done"]);

  // 批量移除：部分失败时保留失败记录，并跳过活动任务。
  const removeState = createDownloads({
    validateDirectory: async (path) => path || "C:\\Downloads",
    start: async () => {},
    cancel: async () => {},
    history: async () => [],
    remove: async (id) => {
      if (id === "task-2") throw new Error("拒绝移除");
    },
  });
  removeState.cards.value = [
    { id: "task-1", status: "done" },
    { id: "task-2", status: "done" },
    { id: "task-3", status: "running" },
  ];
  await removeState.removeMultiple(["task-1", "task-2", "task-3", "missing"]);
  assert.deepEqual(removeState.cards.value.map((card) => card.id), ["task-2", "task-3"]);
  assert.equal(removeState.managementError.value, "部分记录移除失败，请重试");

  // 批量移除期间重复提交只执行一次。
  let calls = 0;
  const guardState = createDownloads({
    validateDirectory: async (path) => path || "C:\\Downloads",
    start: async () => {},
    cancel: async () => {},
    history: async () => [],
    remove: async () => {
      calls++;
      await new Promise((resolve) => setTimeout(resolve, 10));
    },
  });
  guardState.cards.value = [{ id: "guard-1", status: "done" }];
  await Promise.all([guardState.removeMultiple(["guard-1"]), guardState.removeMultiple(["guard-1"])]);
  assert.equal(calls, 1);
  assert.equal(guardState.cards.value.length, 0);

  for (const status of ["queued", "running", "cancelling"]) {
    guardState.cards.value = [{ id: "active", status }];
    await guardState.removeMultiple(["active"]);
    assert.equal(guardState.cards.value.length, 1);
  }
  assert.equal(calls, 1);
  guardState.cards.value = [{ id: "active", status: "done" }];
  await guardState.removeMultiple(["active"]);
  assert.equal(calls, 2);
  assert.equal(guardState.cards.value.length, 0);

  // 选择资格：活动任务不能单选，全选也只覆盖可移除记录。
  const { useGallerySelection } = await vite.ssrLoadModule("/src/composables/useGallerySelection.ts");
  const selection = useGallerySelection();
  const doneCard = { id: "select-1", status: "done" };
  const runningCard = { id: "select-2", status: "running" };
  selection.toggleSelection(runningCard);
  assert.equal(selection.selectedIds.value.has("select-2"), false);
  selection.toggleSelection(doneCard);
  assert.equal(selection.selectedIds.value.has("select-1"), true);
  selection.toggleSelection(doneCard);
  assert.equal(selection.selectedIds.value.has("select-1"), false);
  selection.selectAll([doneCard, runningCard, { id: "select-3", status: "queued" }]);
  assert.deepEqual([...selection.selectedIds.value], ["select-1"]);
  assert.deepEqual(selection.collectSelectableIds([doneCard, runningCard]), ["select-1"]);

  // 阶段文案统一：封装与转码在详情列表与封面遮罩使用同一映射。
  const { isProcessingStage, stageLabel } = await vite.ssrLoadModule("/src/utils/downloadStatus.ts");
  assert.equal(stageLabel("transcoding"), "转码中");
  assert.equal(stageLabel("remuxing"), "封装中");
  assert.equal(stageLabel("video"), "下载视频");
  assert.equal(isProcessingStage("transcoding"), true);
  assert.equal(isProcessingStage("video"), false);


  let recycleCalls = 0;
  const files = createDownloads({
    fileStates: async ids => ids.map(id => ({ id, status: "available", canRecycle: true })),
    prepareDeletion: async ids => ({token:"plan",targets:ids.filter(id=>id!=="missing").map(id=>({id,path:"C:\\"+id,name:id})),skipped:ids.includes("missing")?1:0}),
    executeDeletion: async () => { recycleCalls++; return [{id:"ok",status:"recycled"},{id:"bad",status:"failed",message:"占用"}]; },
    remove: async () => {},
  });
  files.cards.value = [{id:"ok",status:"done",finalPath:"C:\\ok"},{id:"bad",status:"done",finalPath:"C:\\bad"},{id:"missing",status:"done"},{id:"active",status:"running"}];
  await files.recycleMultiple(["ok","bad","missing","active"]);
  assert.deepEqual(files.recycleConfirmation.value.ids,["ok","bad","missing"]);
  assert.equal(files.recycleConfirmation.value.deleteFiles,true);
  files.recycleConfirmation.value = undefined;
  assert.equal(recycleCalls,0);
  await files.recycleMultiple(["ok","bad"]);
  await files.confirmRecycle();
  assert.equal(recycleCalls,1);
  assert.deepEqual(files.cards.value.map(card=>card.id),["bad","missing","active"]);
  await files.recycleMultiple(["bad"]);
  files.recycleConfirmation.value.deleteFiles=false;
  await files.confirmRecycle();
  assert.equal(recycleCalls,1);
  assert.deepEqual(files.cards.value.map(card=>card.id),["missing","active"]);
  assert.equal(progressPercent(event("video","media",latest,{overallDownloaded:180,overallTotal:200})),90);
  assert.equal(progressPercent(event("audio","media",latest,{overallDownloaded:190,overallTotal:200})),95);
  assert.equal(progressPercent(event("publishing","media",latest,{overallDownloaded:200,overallTotal:200})),undefined);

  // 来源平台推断：优先复用 siteId，旧记录按合法 sourceUrl 推断，非法或未知来源不伪造。
  const { resolveSourceBrand } = await vite.ssrLoadModule("/src/utils/fileMetadata.ts");
  assert.deepEqual(resolveSourceBrand({ siteId: "youtube", sourceUrl: "" }), { id: "youtube", name: "YouTube" });
  assert.deepEqual(resolveSourceBrand({ siteId: "Bilibili", sourceUrl: "" }), { id: "bilibili", name: "Bilibili" });
  assert.deepEqual(resolveSourceBrand({ siteId: "lofter", sourceUrl: "" }), { id: "lofter", name: "LOFTER" });
  assert.deepEqual(resolveSourceBrand({ siteId: "", sourceUrl: "https://youtu.be/jNQXAC9IVRw" }), { id: "youtube", name: "YouTube" });
  assert.deepEqual(resolveSourceBrand({ siteId: "", sourceUrl: "https://www.bilibili.com/video/BV1xx411c7mD" }), { id: "bilibili", name: "Bilibili" });
  assert.deepEqual(resolveSourceBrand({ siteId: "", sourceUrl: "https://demo.lofter.com/post/1234_5678" }), { id: "lofter", name: "LOFTER" });
  assert.equal(resolveSourceBrand({ siteId: "", sourceUrl: "https://youtube.com.evil.org/watch?v=jNQXAC9IVRw" }), null);
  assert.equal(resolveSourceBrand({ siteId: "unknown", sourceUrl: "https://example.com/video" }), null);
  assert.equal(resolveSourceBrand({ siteId: "", sourceUrl: "" }), null);

  // DownloadListItem 元数据行渲染：行首 14px 品牌色图标 + 平台名 · 大小 · 时长，未知来源不展示。
  const { createSSRApp, h } = await import("vue");
  const { renderToString } = await import("vue/server-renderer");
  const { default: DownloadListItem } = await vite.ssrLoadModule("/src/components/download/DownloadListItem.vue");
  const renderRow = (card) =>
    renderToString(createSSRApp({ render: () => h(DownloadListItem, { card, busy: false }) }));

  const ytHtml = await renderRow({
    id: "yt-1", taskId: "t1", siteId: "youtube", kind: "video", title: "Demo",
    sourceUrl: "https://www.youtube.com/watch?v=jNQXAC9IVRw", finalPath: "C:\\dl\\Demo.mp4",
    thumbnail: "", createdAt: "", completedAt: "", status: "done", resourceId: 1, codec: "h264",
    fileSize: Math.round(234.2 * 1024 * 1024), durationSeconds: 377,
  });
  assert.match(ytHtml, /brand-icon--color/);
  assert.match(ytHtml, /meta-brand-icon[^>]*width="17"/);
  assert.match(ytHtml, /YouTube · 234\.2 MB · 06:17/);

  const lofterHtml = await renderRow({
    id: "lf-1", taskId: "t2", siteId: "", kind: "image", title: "Img",
    sourceUrl: "https://demo.lofter.com/post/1234_5678", finalPath: "C:\\dl\\Img.jpg",
    thumbnail: "", createdAt: "", completedAt: "", status: "done", resourceId: 1, codec: "",
    fileSize: Math.round(18.6 * 1024 * 1024),
  });
  assert.match(lofterHtml, /brand-icon--color/);
  assert.match(lofterHtml, /LOFTER · 18\.6 MB/);

  const unknownHtml = await renderRow({
    id: "uk-1", taskId: "t3", siteId: "", kind: "video", title: "Legacy",
    sourceUrl: "https://example.com/unknown", finalPath: "C:\\dl\\Legacy.mp4",
    thumbnail: "", createdAt: "", completedAt: "", status: "done", resourceId: 1, codec: "",
    fileSize: Math.round(13.9 * 1024 * 1024), durationSeconds: 255,
  });
  assert.doesNotMatch(unknownHtml, /brand-icon/);
  assert.match(unknownHtml, /13\.9 MB · 04:15/);

  // DownloadCard 左上角来源图标：仅常驻白色品牌图标、悬停显示平台名、选择模式让位于选择操作、未知来源不展示。
  const { default: DownloadCard } = await vite.ssrLoadModule("/src/components/download/DownloadCard.vue");
  const renderCard = (card, extra = {}) =>
    renderToString(createSSRApp({ render: () => h(DownloadCard, { card, busy: false, ...extra }) }));

  const cardYtHtml = await renderCard({
    id: "card-yt", taskId: "t1", siteId: "youtube", kind: "video", title: "Demo",
    sourceUrl: "https://www.youtube.com/watch?v=jNQXAC9IVRw", finalPath: "C:\\dl\\Demo.mp4",
    thumbnail: "", createdAt: "", completedAt: "", status: "done", resourceId: 1, codec: "h264",
  });
  assert.match(cardYtHtml, /class="source-badge"/);
  assert.match(cardYtHtml, /title="YouTube"/);
  assert.match(cardYtHtml, /brand-icon[^>]*width="18"/);
  assert.match(cardYtHtml, /brand-icon--mono/);

  const cardSelectingHtml = await renderCard(
    {
      id: "card-sel", taskId: "t1", siteId: "bilibili", kind: "video", title: "Demo",
      sourceUrl: "https://www.bilibili.com/video/BV1xx411c7mD", finalPath: "C:\\dl\\Demo.mp4",
      thumbnail: "", createdAt: "", completedAt: "", status: "done", resourceId: 1, codec: "h264",
    },
    { selecting: true },
  );
  assert.doesNotMatch(cardSelectingHtml, /class="source-badge"/);

  const cardUnknownHtml = await renderCard({
    id: "card-uk", taskId: "t1", siteId: "", kind: "image", title: "Legacy",
    sourceUrl: "https://example.com/img.jpg", finalPath: "C:\\dl\\Legacy.jpg",
    thumbnail: "", createdAt: "", completedAt: "", status: "done", resourceId: 1, codec: "",
  });
  assert.doesNotMatch(cardUnknownHtml, /class="source-badge"/);

  const group = createDownloads(api);
  const request = { ...params, SelectedImage: [1, 2] };
  await group.doDownload(request, media, {});
  group.handleProgress(event("item-error", "1"));
  group.handleProgress(event("item-error", "2"));
  group.handleProgress(event("error", "", latest, {
    errorCode: "access_denied", message: "站点拒绝访问该资源。",
    result: { succeeded: 0, failed: 2, pending: 0, historyWarnings: 0 },
  }));
  assert.deepEqual(group.cards.value.map((item) => item.status), ["failed", "failed"]);
  assert.equal(group.isDownloading.value, false);
  assert.equal(group.error.value, "站点拒绝访问该资源。");
  await group.doDownload({ ...request, SelectedImage: [1] }, media, {});
  group.handleProgress(event("done", "1", latest, {
    record: { ...group.cards.value[0], status: "done", finalPath: "one.png" },
    message: "文件已下载，历史记录保存失败",
  }));
  group.handleProgress(event("finished", "", latest, {
    result: { succeeded: 1, failed: 0, pending: 0, historyWarnings: 1 },
  }));
  assert.equal(group.cards.value[0].status, "done");
  assert.equal(group.error.value, "文件已下载，历史记录保存失败");
  assert.equal(group.isDownloading.value, false);

  const retired = [];
  const retryGroup = createDownloads({ ...api, dismiss: async (id) => { retired.push(id); } });
  await retryGroup.doDownload(request, media, {});
  const originalTask = latest;
  retryGroup.handleProgress(event("error", "", originalTask));
  await retryGroup.act(retryGroup.cards.value.find(card => card.id === originalTask + "-1"), "retry");
  assert.deepEqual(retired, []);
  await retryGroup.act(retryGroup.cards.value.find(card => card.id === originalTask + "-2"), "retry");
  assert.deepEqual(retired, [originalTask]);

  // 04.1.N.7: 结构化错误摘要、浮动通知去重、部分章节导出确认与首页平台分类契约。
  const { formatDownloadErrorSummary, canExportPartialProgress, canResumeProgress } =
    await vite.ssrLoadModule("/src/utils/downloadStatus.ts");
  assert.equal(
    formatDownloadErrorSummary({
      stage: "error",
      errorCode: "content_protected",
      message: "extractor: 接口拒绝访问或返回错误：https://book.qq.com/secret",
    }),
    "该内容受平台保护，暂不支持直接归档",
  );
  assert.equal(
    formatDownloadErrorSummary({
      stage: "paused",
      pauseReason: "partial_blocked",
      errorCode: "content_protected",
      message: "部分章节受平台保护，已获取 130 / 153 章",
      archiveReady: 130,
      archiveTotal: 153,
    }),
    "部分章节受平台保护，已获取 130 / 153 章",
  );
  assert.equal(
    canExportPartialProgress("paused", { stage: "paused", canExportPartial: true, archiveReady: 130 }),
    true,
  );
  assert.equal(
    canResumeProgress("paused", { stage: "paused", pauseReason: "partial_blocked", canResume: false }),
    false,
  );

  // DownloadListItem 部分失败文学任务展示简洁状态且绝不暴露 extractor 原文。
  const partialBookHtml = await renderRow({
    id: "qq-1", taskId: "qq-task", siteId: "qqreader", kind: "document", title: "急急如律令",
    sourceUrl: "https://book.qq.com/book-detail/59745972", finalPath: "", thumbnail: "",
    createdAt: "", completedAt: "", status: "paused", resourceId: 1, codec: "",
    taskProgress: {
      stage: "paused", pauseReason: "partial_blocked", errorCode: "content_protected",
      message: "部分章节受平台保护，已获取 59 / 64 章",
      errorDetail: "extractor: 内容受加密或平台保护限制",
      archiveReady: 59, archiveTotal: 64, archiveFailed: 5, canResume: false, canExportPartial: true,
    },
  });
  assert.match(partialBookHtml, /QQ 阅读 · 部分章节未完成 · 已获取 59 \/ 64 章/);
  assert.doesNotMatch(partialBookHtml, /extractor:/);

  // 浮动通知去重：重复事件不重复弹，syncTasks 恢复历史暂停任务不弹旧通知，导出需显式确认。
  let exportCalls = 0;
  const bookFlow = createDownloads({
    ...api,
    tasks: async () => [{
      taskId: "restored-qq", siteId: "qqreader", title: "诡秘之主", kind: "document",
      sourceUrl: "https://book.qq.com/book-detail/1", createdAt: "", stage: "paused",
      progress: {
        stage: "paused", pauseReason: "partial_blocked", errorCode: "content_protected",
        message: "部分章节受平台保护，已获取 130 / 153 章",
        archiveReady: 130, archiveTotal: 153, archiveFailed: 23, canResume: false, canExportPartial: true,
      },
    }],
    exportPartial: async (taskId) => {
      exportCalls++;
      assert.equal(taskId, "restored-qq");
    },
  });
  await bookFlow.syncTasks();
  assert.equal(bookFlow.toasts.value.length, 0);
  await bookFlow.act(bookFlow.cards.value[0], "export-partial");
  assert.equal(exportCalls, 0);
  assert.deepEqual(bookFlow.exportPartialConfirmation.value, {
    taskId: "restored-qq", cardId: "restored-qq", title: "诡秘之主", total: 153, ready: 130, missing: 23,
  });
  await bookFlow.confirmExportPartial();
  assert.equal(exportCalls, 1);
  assert.equal(bookFlow.exportPartialConfirmation.value, undefined);

  // 实时失败只弹 1 条通知，同任务同错误重复推送不重复弹窗。
  const liveToast = createDownloads(api);
  await liveToast.doDownload(
    { ...params, Mode: "archive", SelectedImage: [], BookArchive: { SourceID: "qqreader", Format: "epub", ChapterIDs: ["1", "2"] } },
    { siteId: "qqreader", id: "59745972", title: "急急如律令" },
    {},
  );
  const liveTaskId = latest;
  const pausedEvent = event("paused", "", liveTaskId, {
    pauseReason: "partial_blocked", errorCode: "content_protected",
    message: "部分章节受平台保护，已获取 59 / 64 章",
    archiveReady: 59, archiveTotal: 64, archiveFailed: 5, canResume: false, canExportPartial: true,
  });
  liveToast.handleProgress(pausedEvent);
  liveToast.handleProgress(pausedEvent);
  assert.equal(liveToast.toasts.value.length, 1);
  assert.match(liveToast.toasts.value[0].summary, /已获取 59 \/ 64 章/);
  liveToast.clearAllToastTimers();

  // 首页平台分类：常用 8、媒体 10（含 Threads、Pinterest 与小红书）、书籍 5（LOFTER 同时属于媒体与书籍；同 taskId 多文件历史合并计 1 次）。
  const { getSitesForCategory, resolveFrequentSites } =
    await vite.ssrLoadModule("/src/utils/supportedSites.ts");
  assert.deepEqual(
    getSitesForCategory("frequent", []).map((s) => s.id),
    ["bilibili", "youtube", "bluesky", "lofter", "fanqie", "jjwxc", "qidian", "qqreader"],
  );
  assert.deepEqual(
    getSitesForCategory("media", []).map((s) => s.id),
    ["bilibili", "youtube", "twitter", "bluesky", "instagram", "threads", "tiktok", "pinterest", "xiaohongshu", "lofter"],
  );
  assert.deepEqual(
    getSitesForCategory("books", []).map((s) => s.id),
    ["lofter", "fanqie", "jjwxc", "qidian", "qqreader"],
  );
  assert.deepEqual(
    getSitesForCategory("cloud", []).map((s) => s.id),
    ["quark", "baidu", "xunlei"],
  );
  assert.deepEqual(resolveSourceBrand({ siteId: "quark", sourceUrl: "" }), { id: "quark", name: "夸克网盘" });
  assert.deepEqual(resolveSourceBrand({ siteId: "", sourceUrl: "https://pan.quark.cn/s/8d080634f207" }), { id: "quark", name: "夸克网盘" });
  assert.deepEqual(resolveSourceBrand({ siteId: "baidu", sourceUrl: "" }), { id: "baidu", name: "百度网盘" });
  assert.deepEqual(resolveSourceBrand({ siteId: "", sourceUrl: "https://pan.baidu.com/s/1ab580c0dab5b" }), { id: "baidu", name: "百度网盘" });
  assert.deepEqual(resolveSourceBrand({ siteId: "xunlei", sourceUrl: "" }), { id: "xunlei", name: "迅雷云盘" });
  assert.deepEqual(resolveSourceBrand({ siteId: "", sourceUrl: "https://pan.xunlei.com/s/VN_abc123XYZ" }), { id: "xunlei", name: "迅雷云盘" });
  assert.deepEqual(resolveSourceBrand({ siteId: "xiaohongshu", sourceUrl: "" }), { id: "xiaohongshu", name: "小红书" });
  assert.deepEqual(resolveSourceBrand({ siteId: "", sourceUrl: "https://xhslink.cn/o/27gx6tx9hLp" }), { id: "xiaohongshu", name: "小红书" });

  // 夸克通用文件下载队列与列表项渲染（文件类型图标 + 扩展名标签，不伪装成文章或图片）
  const quarkFileHtml = await renderRow({
    id: "qk-1", taskId: "qk-task", siteId: "quark", kind: "file", title: "archive.zip",
    sourceUrl: "https://pan.quark.cn/s/8d080634f207", finalPath: "C:\\dl\\archive.zip",
    thumbnail: "", createdAt: "", completedAt: "", status: "done", resourceId: 1, codec: "",
    format: "zip", fileSize: 10 * 1024 * 1024,
  });
  assert.match(quarkFileHtml, /夸克网盘 · ZIP · 10 MB/);
  const quarkCardHtml = await renderCard({
    id: "qk-card", taskId: "qk-task", siteId: "quark", kind: "file", title: "archive.7z",
    sourceUrl: "https://pan.quark.cn/s/8d080634f207", finalPath: "C:\\dl\\archive.7z",
    thumbnail: "", createdAt: "", completedAt: "", status: "done", resourceId: 1, codec: "",
    format: "7z", fileSize: 5 * 1024 * 1024,
  });
  assert.match(quarkCardHtml, /file-tile-face/);
  assert.match(quarkCardHtml, /7Z/);
  const quarkFailedCardHtml = await renderCard({
    id: "qk-card-fail", taskId: "qk-task", siteId: "quark", kind: "file", title: "archive.pdf",
    sourceUrl: "https://pan.quark.cn/s/8d080634f207", finalPath: "",
    thumbnail: "", createdAt: "", completedAt: "", status: "failed", resourceId: 1, codec: "",
    format: "pdf",
  });
  assert.doesNotMatch(quarkFailedCardHtml, /file-tile-face/);
  const quarkAudioCardHtml = await renderCard({
    id: "qk-audio", taskId: "qk-task", siteId: "quark", kind: "audio", title: "齐豫-大鱼（Live）.mp3",
    sourceUrl: "https://pan.quark.cn/s/ea9adf90591e", finalPath: "C:\\dl\\齐豫-大鱼（Live）.mp3",
    thumbnail: "", createdAt: "", completedAt: "", status: "done", resourceId: 1, codec: "mp3",
    format: "mp3", fileSize: 12760364,
  });
  assert.match(quarkAudioCardHtml, /file-tile-face/);
  assert.match(quarkAudioCardHtml, /齐豫-大鱼（Live）\.mp3/);
  assert.match(quarkAudioCardHtml, /MP3/);
  assert.doesNotMatch(quarkAudioCardHtml, /class="play"/);

  let quarkRequest;
  const quarkFlow = createDownloads({ ...api, start: async (req) => { quarkRequest = req; } });
  const quarkMedia = {
    siteId: "quark",
    id: "8d080634f207",
    title: "测试网盘分享",
    fileShare: { siteId: "quark", shareId: "8d080634f207", title: "测试网盘分享", rootId: "0", sourceUrl: "https://pan.quark.cn/s/8d080634f207" },
  };
  assert.equal(await quarkFlow.doDownload({
    ...params,
    Mode: "file",
    URL: "https://pan.quark.cn/s/8d080634f207",
    SelectedImage: [],
    FileDownload: {
      passcode: "mJJ8",
      selections: [{ id: "dir1", parentId: "0", kind: "directory", name: "资料夹" }],
      confirmTransfer: false,
    },
  }, quarkMedia, {}), true);
  assert.equal(quarkFlow.cards.value[0].kind, "file");
  const quarkTaskId = quarkRequest.TaskID;
  quarkFlow.handleProgress(event("done", "f1", quarkTaskId, {
    record: {
      id: `${quarkTaskId}-f1`, taskId: quarkTaskId, siteId: "quark", kind: "file",
      title: "notes.pdf", sourceUrl: "https://pan.quark.cn/s/8d080634f207",
      finalPath: "C:\\dl\\资料夹\\notes.pdf", thumbnail: "", createdAt: "", completedAt: "",
      status: "done", resourceId: 1, codec: "", format: "pdf", fileSize: 2048,
    },
  }));
  quarkFlow.handleProgress(event("finished", "", quarkTaskId));
  assert.deepEqual(quarkFlow.cards.value.map((c) => c.finalPath), ["C:\\dl\\资料夹\\notes.pdf"]);
  assert.deepEqual(resolveSourceBrand({ siteId: "pinterest", sourceUrl: "" }), { id: "pinterest", name: "Pinterest" });
  assert.deepEqual(resolveSourceBrand({ siteId: "", sourceUrl: "https://pin.it/JiNmL8uct" }), { id: "pinterest", name: "Pinterest" });
  assert.deepEqual(resolveSourceBrand({ siteId: "threads", sourceUrl: "" }), { id: "threads", name: "Threads" });
  assert.deepEqual(resolveSourceBrand({ siteId: "", sourceUrl: "https://www.threads.net/@threads/post/DgifrpYEmWa" }), { id: "threads", name: "Threads" });
  const ranked = resolveFrequentSites([
    { id: "a1", taskId: "t-img", siteId: "twitter", status: "done" },
    { id: "a2", taskId: "t-img", siteId: "twitter", status: "done" },
    { id: "a3", taskId: "t-img", siteId: "twitter", status: "done" },
    { id: "b1", taskId: "t-tk1", siteId: "tiktok", status: "done" },
    { id: "b2", taskId: "t-tk2", siteId: "tiktok", status: "done" },
  ]);
  assert.equal(ranked.length, 8);
  assert.equal(ranked[0].id, "tiktok");
  assert.equal(ranked[1].id, "twitter");

  console.log("下载图库任务状态回归通过");
} finally {
  await vite.close();
}
