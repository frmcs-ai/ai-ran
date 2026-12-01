/* Copyright (c) 2026 MakeMyTechnology. All rights reserved. */
(() => {
  const root = document.getElementById("operations");
  const button = document.getElementById("ops-refresh");
	const logFilters = document.getElementById("ops-log-filters");
	const logError = document.getElementById("ops-log-error");
	const componentFilter = document.getElementById("ops-log-component");
	const componentTabs = document.getElementById("ops-component-tabs");
	const componentPanels = document.getElementById("ops-component-panels");
	const logRoleTabs = document.getElementById("ops-log-role-tabs");
	const logRoleFilter = document.getElementById("ops-log-role");
	const layerFilter = document.getElementById("ops-log-layer");
	const moduleFilter = document.getElementById("ops-log-module");
  if (!root || !button || !document.getElementById("ops-total")) return;
  const scopedComponent = root.dataset.componentId || "";
  const componentURL = (name) => `${root.dataset.componentBase}/${encodeURIComponent(name)}`;

  const schemaVersion = "mmt.gnb.operations/v2";
	const logSchemaVersion = "mmt.gnb.logs/v2";
  const relationshipLabels = {estate: "Management plane", "ric-domain": "Control plane"};
  const escape = (value) => {
    const node = document.createElement("span");
    node.textContent = value == null || value === "" ? "n/a" : String(value);
    return node.innerHTML;
  };
  // Timestamps render in the viewer's local machine time; the NEs record
  // UTC, and the UTC instant stays on the cell as its title for cross-
  // reference with the NE journals.
  const pad = (n, w = 2) => String(n).padStart(w, "0");
  const time = (value) => {
    if (!value) return "n/a";
    const d = new Date(value);
    if (Number.isNaN(d.getTime())) return String(value);
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`;
  };
  const utc = (value) => {
    if (!value) return "";
    const d = new Date(value);
    return Number.isNaN(d.getTime()) ? String(value) : d.toISOString();
  };
  const level = (value) => String(value).toUpperCase();
  const latencyMS = (value, name) => {
    const latency = Number(value) / 1000000;
    if (!Number.isFinite(latency)) throw new Error(`operations target ${name} has invalid latency`);
    return `${latency.toFixed(1)} ms`;
  };
  const validate = (payload) => {
    if (!payload || payload.schema_version !== schemaVersion || typeof payload.gnb_id !== "string") {
      throw new Error(`operations response must use ${schemaVersion}`);
    }
    if (!Array.isArray(payload.components) || !Array.isArray(payload.relationships)) {
      throw new Error("operations response is missing components or relationships");
    }
    if (payload.gnb_id !== root.dataset.gnbId || (scopedComponent &&
        (payload.relationships.length || payload.components.some((item) => item.name !== scopedComponent)))) {
      throw new Error("operations response does not match this workspace scope");
    }
    for (const component of payload.components) {
      if (!component || component.scope !== "gnb" || typeof component.name !== "string" || typeof component.role !== "string" || typeof component.status !== "string") {
        throw new Error("gNB execution component identity, scope, or status is invalid");
      }
      if (!Array.isArray(component.logs) || !Array.isArray(component.kpis) || !Array.isArray(component.faults)) {
        throw new Error(`gNB component ${component.name} is missing signal arrays`);
      }
    }
    for (const relationship of payload.relationships) {
      if (!relationship || !relationshipLabels[relationship.scope] || typeof relationship.name !== "string" || typeof relationship.role !== "string" || typeof relationship.status !== "string" || !Array.isArray(relationship.gnb_ids)) {
        throw new Error("shared-service relationship identity, scope, association, or status is invalid");
      }
    }
    return payload;
  };
  const relationshipCard = (relationship) => {
    const healthy = relationship.healthy === true;
    const count = relationship.gnb_ids.length;
    const ids = count ? relationship.gnb_ids.join(", ") : "Estate only";
    const error = relationship.last_error ? `<div class="small text-warning mt-2 text-break">${escape(relationship.last_error)}</div>` : "";
    const workspace = relationship.scope === "ric-domain" ? "ric" : "smo";
    return `<article class="ops-relationship scope-${escape(relationship.scope)} ${healthy ? "is-healthy" : "is-attention"}"><div class="d-flex justify-content-between align-items-start gap-2"><div><div class="fw-semibold">${escape(relationship.name)}</div><div class="small text-secondary text-uppercase">${escape(relationship.role)}</div></div><span class="status-dot"><span></span>${escape(relationship.status)}</span></div><div class="mt-3 d-flex justify-content-between align-items-center gap-2"><span class="badge ops-scope-badge">${escape(relationshipLabels[relationship.scope])}</span><span class="small">${count} associated gNB${count === 1 ? "" : "s"}</span></div><div class="mono small text-secondary mt-2">${escape(ids)}</div><div class="ops-component-meta"><span>${escape(latencyMS(relationship.latency, relationship.name))}</span><span>${escape(time(relationship.last_poll_at))}</span></div>${error}<a class="small mt-2 d-inline-block" href="/operations/${workspace}/${encodeURIComponent(relationship.name)}">Open ${escape(relationshipLabels[relationship.scope])} workspace <i class="bi bi-arrow-right"></i></a></article>`;
  };
  const componentCard = (component) => {
    const healthy = component.healthy === true;
    const configStatus = component.effective_config_status || "not-configured";
    const configLink = configStatus === "ready"
      ? `<a class="small mt-2 d-inline-block" href="${componentURL(component.name)}#configuration">View effective configuration <i class="bi bi-arrow-right"></i></a>`
      : (configStatus !== "not-configured" ? `<div class="small text-warning mt-2">Configuration: ${escape(configStatus)}${component.effective_config_error ? " - " + escape(component.effective_config_error) : ""}</div>` : "");
    const error = component.last_error ? `<div class="small text-warning mt-2 text-break">${escape(component.last_error)}</div>` : "";
    return `<article class="ops-component ${healthy ? "is-healthy" : "is-attention"}"><div class="d-flex justify-content-between align-items-start gap-2"><div><div class="fw-semibold"><a href="${componentURL(component.name)}">${escape(component.name)}</a></div><div class="small text-secondary text-uppercase">${escape(component.role)}</div></div><span class="status-dot"><span></span>${escape(component.status)}</span></div><div class="ops-component-meta"><span>${escape(latencyMS(component.latency, component.name))}</span><span>${escape(time(component.last_poll_at))}</span></div><div class="d-flex gap-2 small"><span>${component.kpis.length} KPI</span><span>${component.faults.length} faults</span><span>${component.logs.length} logs</span></div>${error}<div class="d-flex gap-3 mt-3"><a class="btn btn-sm btn-primary" href="${componentURL(component.name)}">Open component</a><a class="btn btn-sm btn-outline-secondary" href="${componentURL(component.name)}" target="_blank" rel="noopener noreferrer">Open in new tab <i class="bi bi-box-arrow-up-right"></i></a></div>${configLink}</article>`;
  };
	const renderComponentWorkspace = (components) => {
		if (!componentTabs || !componentPanels) return;
		componentTabs.innerHTML = `<a class="active" href="/gnb/${encodeURIComponent(root.dataset.gnbId)}#components" data-component-tab="">All components</a>${components.map((component) => `<a href="${componentURL(component.name)}" data-component-tab="${escape(component.name)}"><span class="text-uppercase">${escape(component.role)}</span> · ${escape(component.name)}</a>`).join("")}`;
		const empty = '<div class="empty-card"><i class="bi bi-cpu me-2"></i>No CU/DU execution component is explicitly associated with this gNB.</div>';
		componentPanels.innerHTML = `<div class="ops-component-grid">${components.length ? components.map(componentCard).join("") : empty}</div>`;
	};
	const entityText = (entity) => {
		if (!entity) return ["-", "-"];
		const primary = [
			entity.ue_id ? `UE ${entity.ue_id}` : "",
			entity.rnti ? `RNTI ${entity.rnti}` : "",
			entity.cell_id ? `cell ${entity.cell_id}` : "",
		].filter(Boolean).join(" ");
		const procedure = [
			entity.cu_ue_f1ap_id ? `CU-F1 ${entity.cu_ue_f1ap_id}` : "",
			entity.du_ue_f1ap_id ? `DU-F1 ${entity.du_ue_f1ap_id}` : "",
			entity.ran_ue_ngap_id ? `NGAP ${entity.ran_ue_ngap_id}` : "",
			entity.pdu_session_id ? `PDU ${entity.pdu_session_id}` : "",
			entity.srb_id ? `SRB ${entity.srb_id}` : "",
			entity.drb_id ? `DRB ${entity.drb_id}` : "",
		].filter(Boolean).join(" ");
		return [primary || "-", procedure || "-"];
	};
	const associationText = (association) => {
		if (!association) return ["-", "-", "-"];
		const identity = [association.interface, association.state].filter(Boolean).join(" / ");
		const procedure = [association.procedure, association.event].filter(Boolean).join(" · ");
		const path = [association.local_endpoint, association.remote_endpoint].filter(Boolean).join(" → ");
		const transport = [
			association.transport,
			association.association_id ? `assoc ${association.association_id}` : "",
			association.peer_node ? `peer ${association.peer_node}` : "",
			association.ppid ? `PPID ${association.ppid}` : "",
			association.streams ? `${association.streams} streams` : "",
		].filter(Boolean).join(" · ");
		return [identity || "-", procedure || "-", [path, transport].filter(Boolean).join(" | ") || "-"];
	};
	const messageContextText = (m) => m ? [m.interface, `${m.from} → ${m.to}`, m.procedure, m.stage, m.outcome,
		[m.local_endpoint, m.remote_endpoint].filter(Boolean).join(" ↔ "), m.association_id ? `assoc ${m.association_id}` : "",
		`stream ${m.stream}`, `${m.bytes} wire bytes`].filter(Boolean) : [];
	const logRow = (entry) => {
		const inline = (parts) => parts.filter((part) => part && part !== "-").join(" · ") || "-";
		const entity = inline(entityText(entry.entity));
		// Radio time is the emitting NF's own SFN/slot (the DU's MAC clock); a
		// record without one (CU, before the PNF clock runs) shows nothing.
		const radio = entry.sfn ? `${entry.sfn}/${entry.slot}` : "";
		return `<tr><td class="mono small text-nowrap">${entry.sequence === undefined || entry.sequence === null ? "" : escape(String(entry.sequence))}</td><td class="mono small text-nowrap" title="${escape(utc(entry.at))}">${escape(time(entry.at))}</td><td class="mono small text-nowrap">${radio ? escape(radio) : ""}</td><td><span class="badge lvl-${escape(level(entry.level).toLowerCase())}">${escape(level(entry.level))}</span></td><td class="ops-log-source text-nowrap"><span class="badge text-bg-secondary">${escape(entry.component)}</span><span class="mono small"> / ${escape(entry.layer)} / ${escape(entry.module)}</span></td><td class="mono small">${escape(entity)}</td><td class="ops-message">${escape(entry.message)}</td></tr>`;
	};
	const logBody = document.getElementById("ops-log-body");
	// Sort the displayed, bounded live window without mutating source records.
	// Keep nanosecond timestamp ordering and integer identifiers lossless.
	const logTimestamp = (value) => {
		if (!value) return null;
		const ms = Date.parse(value);
		if (!Number.isFinite(ms)) return null;
		const fraction = String(value).match(/\.(\d+)(?:Z|[+-]\d{2}:\d{2})$/i)?.[1] || "";
		return BigInt(ms) * 1000000n + BigInt(fraction.slice(3).padEnd(6, "0").slice(0, 6));
	};
	const naturalOrder = new Intl.Collator(undefined, {numeric:true, sensitivity:"base"});
	const compareLogValue = (a, b, direction) => {
		const missingA = a === undefined || a === null || a === "";
		const missingB = b === undefined || b === null || b === "";
		if (missingA || missingB) return missingA === missingB ? 0 : missingA ? 1 : -1;
		let order;
		const integer = /^(?:[+-]?\d+|0x[0-9a-f]+)$/i;
		if (integer.test(String(a)) && integer.test(String(b))) {
			const left = BigInt(a), right = BigInt(b);
			order = left < right ? -1 : left > right ? 1 : 0;
		} else order = naturalOrder.compare(String(a), String(b));
		return direction === "asc" ? order : -order;
	};
	const severityOrder = {DEBUG:0, INFO:1, WARN:2, ERROR:3};
	const logSortColumns = {
		sequence: {label:"Seq", initial:"desc", asc:"lowest first", desc:"highest first", values:(e) => [e.component, e.sequence]},
		time: {label:"Time", initial:"desc", asc:"oldest first", desc:"newest first", values:(e) => [logTimestamp(e.at)]},
		radio: {label:"SFN/Slot", initial:"desc", asc:"earliest slot first", desc:"latest slot first", values:(e) => [e.sfn === undefined || e.sfn === "" ? null : Number(e.sfn), e.slot === undefined || e.slot === "" ? null : Number(e.slot)]},
		level: {label:"Level", initial:"desc", asc:"DEBUG → ERROR", desc:"ERROR → DEBUG", values:(e) => [severityOrder[e.level]]},
		component: {label:"Component / layer / module", initial:"asc", values:(e) => [e.component, e.layer, e.module]},
		entity: {label:"UE entity", initial:"asc", values:(e) => {
			const u = e.entity;
			return [u?.ue_id, u?.rnti, u?.cell_id, u?.cu_ue_f1ap_id, u?.du_ue_f1ap_id, u?.ran_ue_ngap_id, u?.pdu_session_id, u?.srb_id, u?.drb_id];
		}},
		message: {label:"Message", initial:"asc", values:(e) => [e.message]},
	};
	// Seq is the ring-entry order. Timestamps are stamped earlier, in the emitting
	// thread, so records from different threads can cross in time; Seq does not.
	let logSort = {column:"sequence", direction:"desc"};
	let logEntries = null;
	const sortButtons = Array.from(root.querySelectorAll("[data-log-sort]"));
	const logSortStatus = document.getElementById("ops-log-sort-status");
	const compareLogEntries = (a, b) => {
		const column = logSortColumns[logSort.column];
		const left = column.values(a), right = column.values(b);
		for (let i = 0; i < left.length; i++) {
			const order = compareLogValue(left[i], right[i], logSort.direction);
			if (order) return order;
		}
		// Time remains the secondary preference for every other column.
		return compareLogValue(logTimestamp(a.at), logTimestamp(b.at), "desc") ||
			compareLogValue(a.sequence, b.sequence, logSort.column === "time" ? logSort.direction : "desc") ||
			naturalOrder.compare(a.component, b.component);
	};
	const renderLogEntries = () => {
		if (logEntries === null) return;
		const ordered = [...logEntries].sort(compareLogEntries);
		document.getElementById("ops-log-body").innerHTML = ordered.length ? ordered.map(logRow).join("") : '<tr><td colspan="7" class="text-secondary text-center py-4">No gNB log records match the current filters</td></tr>';
		for (const control of sortButtons) {
			const column = logSortColumns[control.dataset.logSort], active = control.dataset.logSort === logSort.column;
			const next = active ? (logSort.direction === "asc" ? "desc" : "asc") : column.initial;
			control.disabled = false;
			control.closest("th").setAttribute("aria-sort", active ? (logSort.direction === "asc" ? "ascending" : "descending") : "none");
			control.querySelector("[data-log-sort-indicator]").textContent = active ? (logSort.direction === "asc" ? "↑" : "↓") : "↕";
			const action = `Sort ${column.label}: ${column[next] || (next === "asc" ? "ascending" : "descending")}`;
			control.setAttribute("aria-label", action);
			control.title = `${action}. Sorts the displayed live window; missing values stay last.`;
		}
		const column = logSortColumns[logSort.column];
		if (logSortStatus) logSortStatus.textContent = `${column.label}: ${column[logSort.direction] || (logSort.direction === "asc" ? "ascending" : "descending")} · latest ${ordered.length} matching records`;
	};
	for (const control of sortButtons) control.addEventListener("click", () => {
		const column = control.dataset.logSort;
		logSort = {column, direction:column === logSort.column ? (logSort.direction === "asc" ? "desc" : "asc") : logSortColumns[column].initial};
		renderLogEntries();
	});
	const observedUEs = (components) => {
		const rows = new Map();
		const logs = components.flatMap((component) => component.logs).sort((a, b) => String(b.at).localeCompare(String(a.at)));
		for (const entry of logs) {
			const entity = entry.entity;
			if (!entity) continue;
			const key = entity.rnti ? `rnti:${entity.rnti}` : entity.ue_id ? `ue:${entity.ue_id}` : entity.ran_ue_ngap_id ? `ngap:${entity.ran_ue_ngap_id}` : (entity.cu_ue_f1ap_id || entity.du_ue_f1ap_id) ? `f1:${entity.cu_ue_f1ap_id || ""}:${entity.du_ue_f1ap_id || ""}` : "";
			if (!key) continue;
			let row = rows.get(key);
			if (!row) {
				row = {ue_id:"", rnti:"", cell_id:"", cu_ue_f1ap_id:"", du_ue_f1ap_id:"", ran_ue_ngap_id:"", pdu_session_id:"", srb_id:"", drb_id:"", last_seen:entry.at, components:new Set()};
				rows.set(key, row);
			}
			for (const field of ["ue_id", "rnti", "cell_id", "cu_ue_f1ap_id", "du_ue_f1ap_id", "ran_ue_ngap_id", "pdu_session_id", "srb_id", "drb_id"]) if (!row[field] && entity[field]) row[field] = entity[field];
			if (entry.component) row.components.add(entry.component);
		}
		return Array.from(rows.values());
	};
	const renderObservedUEs = (components) => {
		const rows = observedUEs(components);
		const body = document.getElementById("ops-ue-body");
		if (body) body.innerHTML = rows.length ? rows.map((ue) => `<tr><td class="mono small">UE ${escape(ue.ue_id || "-")} · RNTI ${escape(ue.rnti || "-")}</td><td class="mono small">${escape(ue.cell_id || "-")}</td><td class="mono small">CU-F1 ${escape(ue.cu_ue_f1ap_id || "-")} · DU-F1 ${escape(ue.du_ue_f1ap_id || "-")} · NGAP ${escape(ue.ran_ue_ngap_id || "-")}</td><td class="mono small">PDU ${escape(ue.pdu_session_id || "-")} · SRB ${escape(ue.srb_id || "-")} · DRB ${escape(ue.drb_id || "-")}</td><td class="small">${escape(Array.from(ue.components).sort().join(", "))}</td><td class="mono small text-nowrap">${escape(time(ue.last_seen))}</td></tr>`).join("") : '<tr><td colspan="6" class="text-secondary text-center py-4">No structured UE entities are present in the retained CU/DU log window.</td></tr>';
		const count = document.getElementById("gnb-tab-ue-count");
		if (count) count.textContent = rows.length;
	};
	const observedInterfaces = (components) => {
		const rows = new Map();
		const logs = components.flatMap((component) => component.logs).sort((a, b) =>
			compareLogValue(logTimestamp(a.at), logTimestamp(b.at), "desc") || compareLogValue(a.sequence, b.sequence, "desc"));
		for (const entry of logs) {
			const association = entry.association;
			if (!association) continue;
			// Keep runs, local sockets and explicitly different peer identities separate.
			// Never guess that a peer alias identifies a registered CU/DU or shared service.
			const key = encodeURIComponent(JSON.stringify([entry.component, entry.run_id || "", association.interface, association.transport,
				association.local_endpoint || "", association.peer_node || "", association.association_id || "", association.remote_endpoint || ""]));
			if (!rows.has(key)) rows.set(key, {...association, key, component:entry.component, role:entry.role, last_seen:entry.at,
				run_id:entry.run_id, correlation_id:entry.correlation_id, message:entry.message});
		}
		return Array.from(rows.values()).sort((a, b) => `${a.component}.${a.interface}.${a.peer_node || ""}`.localeCompare(`${b.component}.${b.interface}.${b.peer_node || ""}`));
	};
	const connectionMap = document.getElementById("ops-connection-map");
	let connectionRows = [], connectionComponents = [], selectedConnection = "", connectionRefreshFailed = false;
	const sourceAvailable = (component) => component?.healthy === true;
	const connectionTone = (item, component) => connectionRefreshFailed || !sourceAvailable(component) ? "stale" :
		(["connected", "connecting", "down"].includes(item.state) ? item.state : "unknown");
	const renderConnectionEvidence = () => {
		const panel = document.getElementById("ops-connection-evidence"), fields = document.getElementById("ops-connection-fields");
		if (!panel || !fields) return;
		panel.classList.toggle("d-none", !selectedConnection);
		const item = connectionRows.find((row) => row.key === selectedConnection);
		if (!item) {
			fields.innerHTML = selectedConnection ? "<dt>Evidence unavailable</dt><dd>The selected association is no longer in this retained snapshot. Select another connection.</dd>" : "";
			return;
		}
		const component = connectionComponents.find((row) => row.name === item.component);
		const values = [["Reporting component", item.component], ["Role", item.role], ["Interface", item.interface],
			["Last reported state", item.state], ["Reporting status", connectionRefreshFailed ? "Refresh failed — last-known evidence" : component?.status],
			["Last component poll", component?.last_poll_at], ["Last association event", item.last_seen],
			["Transport", item.transport], ["Reported peer", item.peer_node], ["Association ID", item.association_id],
			["Local endpoint", item.local_endpoint], ["Remote endpoint", item.remote_endpoint],
			["Procedure (not a completion assertion)", item.procedure], ["Event", item.event], ["PPID", item.ppid], ["Streams", item.streams],
			["Run ID", item.run_id], ["Correlation ID", item.correlation_id], ["Message", item.message]];
		fields.innerHTML = values.map(([name, value]) => `<dt>${escape(name)}</dt><dd>${escape(value)}</dd>`).join("");
	};
	const renderConnectionMap = () => {
		if (!connectionMap) return;
		const focusedKey = document.activeElement?.dataset?.connectionKey;
		connectionMap.innerHTML = connectionComponents.length ? connectionComponents.map((component) => {
			const rows = connectionRows.filter((item) => item.component === component.name);
			const available = !connectionRefreshFailed && sourceAvailable(component);
			const lanes = rows.length ? rows.map((item) => {
				const tone = connectionTone(item, component);
				const state = tone === "stale" ? `Last-known: ${item.state}` : `Reported: ${item.state}`;
				return `<div class="ops-connection-lane connection-${tone}"><div class="ops-connection-wire"><button type="button" class="ops-connection-link" data-connection-key="${item.key}" aria-pressed="${item.key === selectedConnection}" aria-controls="ops-connection-evidence"><strong>${escape(item.interface)}</strong><span>${escape(state)}</span><small>${escape(item.transport)} · details</small><span class="visually-hidden"> from ${escape(component.name)} to ${escape(item.peer_node || item.remote_endpoint || "unidentified peer")}; association ${escape(item.association_id || "not reported")}</span></button></div><div class="ops-connection-peer"><div class="ops-connection-caption">Reported peer</div><strong>${escape(item.peer_node || "Unidentified peer")}</strong><div class="mono small text-secondary">${escape(item.remote_endpoint || "Endpoint not reported")}</div><div class="small text-secondary">Last event ${escape(time(item.last_seen))}</div></div></div>`;
			}).join("") : '<div class="ops-connection-empty">No association evidence in the retained window. No connection is inferred.</div>';
			return `<article class="ops-connection-group"><div class="ops-connection-source"><div class="ops-connection-caption">Reporting component · ${escape(component.role)}</div><a class="fw-semibold" href="${componentURL(component.name)}">${escape(component.name)}</a><div class="small ${available ? "text-secondary" : "text-warning"}">${available ? "Reporting available" : "Reporting unavailable · last-known only"}</div><div class="small text-secondary">Last poll ${escape(time(component.last_poll_at))}</div></div><div class="ops-connection-branches">${lanes}</div></article>`;
		}).join("") : '<p class="small text-secondary mb-0">No CU/DU components are present in this snapshot. No connections are inferred.</p>';
		// Preserve keyboard focus across refresh without putting telemetry in selectors.
		if (focusedKey) for (const control of connectionMap.querySelectorAll("[data-connection-key]")) {
			if (control.dataset.connectionKey === focusedKey) control.focus({preventScroll:true});
		}
		const count = document.getElementById("ops-connection-count");
		if (count) count.textContent = `${connectionRows.length} observed association${connectionRows.length === 1 ? "" : "s"} · ${connectionComponents.length} reporting component${connectionComponents.length === 1 ? "" : "s"}`;
		const warning = document.getElementById("ops-connection-warning");
		if (warning) {
			const unavailable = connectionComponents.filter((item) => !sourceAvailable(item));
			warning.classList.toggle("d-none", !connectionRefreshFailed && !unavailable.length);
			warning.textContent = connectionRefreshFailed ? "Snapshot refresh failed. All displayed links are last-known evidence; current connection states are unconfirmed." :
				`Reporting unavailable: ${unavailable.map((item) => item.name).join(", ")}. Their links show last-known evidence, not confirmed current connections.`;
		}
		renderConnectionEvidence();
	};
	if (connectionMap) connectionMap.addEventListener("click", (event) => {
		const control = event.target.closest("[data-connection-key]");
		if (!control || !connectionMap.contains(control)) return;
		selectedConnection = control.dataset.connectionKey;
		renderConnectionMap();
		document.getElementById("ops-connection-evidence")?.scrollIntoView({block:"nearest"});
	});
	const renderObservedInterfaces = (components) => {
		const rows = observedInterfaces(components);
		connectionRows = rows;
		connectionComponents = components;
		connectionRefreshFailed = false;
		renderConnectionMap();
		const body = document.getElementById("ops-interface-body");
		if (body) body.innerHTML = rows.length ? rows.map((item) => {
			const stateClass = item.state === "connected" ? "text-bg-success" : item.state === "down" ? "text-bg-danger" : "text-bg-warning";
			return `<tr><td><span class="badge text-bg-secondary">${escape(item.component)}</span> / <span class="small text-secondary text-uppercase">${escape(item.role)}</span></td><td class="mono">${escape(item.interface)}</td><td><span class="badge ${stateClass}">${escape(item.state)}</span></td><td class="mono small">${escape(item.transport)}</td><td class="mono small">${escape(item.peer_node || "-")} · ${escape(item.association_id || "-")}</td><td class="mono small">${escape(item.procedure || "-")} · ${escape(item.event)}</td><td class="mono small">${escape(item.local_endpoint || "-")} → ${escape(item.remote_endpoint || "-")}</td><td class="mono small text-nowrap">${escape(time(item.last_seen))}</td></tr>`;
		}).join("") : '<tr><td colspan="8" class="text-secondary text-center py-4">No structured CU/DU association events are present in the retained log window.</td></tr>';
		const count = document.getElementById("gnb-tab-interface-count");
		if (count) count.textContent = rows.length;
	};
	let logFacets = null;
	const suggestionInputs = logFilters ? Array.from(logFilters.querySelectorAll("[data-log-suggestion]")) : [];
	const additionalFilters = document.getElementById("ops-log-additional-filters");
	const additionalCount = document.getElementById("ops-log-additional-count");
	const updateAdditionalCount = () => {
		if (!additionalFilters || !additionalCount) return;
		const active = Array.from(additionalFilters.querySelectorAll("input[name], select[name]")).filter((input) =>
			input.value.trim() !== String(input.defaultValue || "").trim()).length;
		additionalCount.textContent = active ? `${active} active` : "";
		additionalCount.classList.toggle("d-none", active === 0);
	};
	const replaceOptions = (select, values, emptyLabel, preserve = true) => {
		if (!select) return;
		const selected = select.value;
		select.replaceChildren(new Option(emptyLabel, ""));
		for (const value of values) select.add(new Option(value, value));
		// Never silently broaden a filter when its value ages out of retention.
		if (selected && preserve && !values.includes(selected)) select.add(new Option(`${selected} (not currently available)`, selected));
		if (values.includes(selected) || (selected && preserve)) select.value = selected;
	};
	const updateModuleOptions = (preserve = true) => {
		if (!logFacets) return;
		const selectedLayer = layerFilter ? layerFilter.value : "";
		const values = selectedLayer
			? (logFacets.modules_by_layer[selectedLayer] || [])
			: Object.values(logFacets.modules_by_layer).flat().filter((value, index, all) => all.indexOf(value) === index).sort();
		replaceOptions(moduleFilter, values, selectedLayer ? `All ${selectedLayer} modules` : "All modules", preserve);
	};
	const updateLogFacets = (facets) => {
		const strings = (values) => Array.isArray(values) && values.every((value) => typeof value === "string");
		if (!facets || !strings(facets.components) || !strings(facets.layers) || !facets.modules_by_layer ||
		    !facets.configured_modules_by_layer || !facets.values ||
		    !Object.values(facets.modules_by_layer).every(strings) || !Object.values(facets.configured_modules_by_layer).every(strings) ||
		    !Object.values(facets.values).every(strings) || suggestionInputs.some((input) => !strings(facets.values[input.dataset.logSuggestion]))) {
			throw new Error("log response is missing valid filter choices");
		}
		logFacets = facets;
		replaceOptions(componentFilter, facets.components, "All components");
		replaceOptions(layerFilter, facets.layers, "All layers");
		updateModuleOptions();
		for (const input of suggestionInputs) {
			const field = input.dataset.logSuggestion, values = facets.values[field];
			document.getElementById(`ops-log-values-${field}`).replaceChildren(...values.map((value) => new Option(value, value)));
			document.getElementById(`ops-log-hint-${field}`).textContent = values.length ? `${values.length} observed values` : "Not observed in this scope";
		}
	};
	const selectLogRole = (role) => {
		if (logRoleFilter) logRoleFilter.value = role;
		if (logRoleTabs) for (const tab of logRoleTabs.querySelectorAll("[data-log-role]")) tab.classList.toggle("active", tab.dataset.logRole === role);
	};
	const logQuery = () => {
		const params = new URLSearchParams();
		for (const [name, value] of new FormData(logFilters).entries()) {
			if (String(value).trim() !== "") params.set(name, String(value).trim());
		}
		return params.toString();
	};
	let logRequest = 0;
	// Pause keeps the rows on screen (sorting still works on them) while the
	// periodic refresh and filter changes stop replacing them; Resume reloads.
	let logsPaused = false;
	const pauseButton = document.getElementById("ops-log-pause");
	if (pauseButton) pauseButton.addEventListener("click", () => {
		logsPaused = !logsPaused;
		pauseButton.textContent = logsPaused ? "Resume" : "Pause";
		pauseButton.setAttribute("aria-pressed", logsPaused ? "true" : "false");
		pauseButton.classList.toggle("active", logsPaused);
		if (!logsPaused) loadLogs().catch(() => {});
	});
	const loadLogs = async () => {
		if (!logFilters || logsPaused) return;
		updateAdditionalCount();
		const request = ++logRequest, query = logQuery();
		const current = () => request === logRequest && query === logQuery();
		try {
		const response = await fetch(`${root.dataset.logsEndpoint}?${query}`, {headers: {Accept: "application/json"}, cache: "no-store"});
		if (!current()) return;
		if (!response.ok) throw new Error((await response.text()).trim() || `${response.status} ${response.statusText}`);
		const payload = await response.json();
		if (!current()) return;
		if (!payload || payload.schema_version !== logSchemaVersion || payload.gnb_id === undefined || !Array.isArray(payload.entries)) {
			throw new Error(`log response must use ${logSchemaVersion}`);
		}
		if (payload.gnb_id !== root.dataset.gnbId || (scopedComponent && payload.entries.some((entry) => entry.component !== scopedComponent))) {
			throw new Error("log response does not match this workspace scope");
		}
		updateLogFacets(payload.facets);
		logEntries = payload.entries;
		renderLogEntries();
		const logCount = document.getElementById("gnb-tab-log-count");
		if (logCount) logCount.textContent = payload.entries.length;
		logError.classList.add("d-none");
		logError.textContent = "";
		} catch (error) { if (current()) throw error; }
	};
  let operationsLoading = false;
  const load = async () => {
    if (operationsLoading) return;
    operationsLoading = true;
    let associationsRefreshed = false;
    button.disabled = true;
    button.innerHTML = '<span class="spinner-border spinner-border-sm me-1"></span>Refreshing';
    try {
      const response = await fetch(root.dataset.endpoint, {headers: {Accept: "application/json"}, cache: "no-store"});
      if (!response.ok) throw new Error(`${response.status} ${response.statusText}`);
      const payload = validate(await response.json());
      button.title = "";
      button.classList.remove("btn-danger");
      const components = payload.components;
      const relationships = payload.relationships;
      const healthy = components.filter((row) => row.healthy === true).length;
      const relationshipHealthy = relationships.filter((row) => row.healthy === true).length;
      const kpis = components.flatMap((row) => row.kpis).sort((a, b) => `${a.component}.${a.name}`.localeCompare(`${b.component}.${b.name}`));
      const faults = components.flatMap((row) => row.faults).sort((a, b) => String(b.at).localeCompare(String(a.at)));
      const relationshipPanel = document.getElementById("ops-relationships");
      if (relationshipPanel) relationshipPanel.innerHTML = relationships.length ? relationships.map(relationshipCard).join("") : '<div class="empty-card"><i class="bi bi-link-45deg me-2"></i>No SMO or RIC relationship is associated with this gNB.</div>';
      const unobserved = document.getElementById("ops-component-unobserved");
      if (unobserved) unobserved.classList.toggle("d-none", components.length === 1);
      const selectedComponent = document.getElementById("ops-selected-component");
      if (selectedComponent) selectedComponent.innerHTML = components.map(componentCard).join("");
      renderComponentWorkspace(components);
      renderObservedUEs(components);
      renderObservedInterfaces(components);
      associationsRefreshed = true;
      document.getElementById("ops-total").textContent = components.length;
      document.getElementById("ops-healthy").textContent = healthy;
      document.getElementById("ops-health-total").textContent = components.length;
      const relationshipHealthyCount = document.getElementById("ops-relationship-healthy");
      const relationshipTotalCount = document.getElementById("ops-relationship-total");
      if (relationshipHealthyCount) relationshipHealthyCount.textContent = relationshipHealthy;
      if (relationshipTotalCount) relationshipTotalCount.textContent = relationships.length;
      document.getElementById("ops-fault-count").textContent = faults.length;
      const kpiCount = document.getElementById("gnb-tab-kpi-count");
      const faultCount = document.getElementById("gnb-tab-fault-count");
      if (kpiCount) kpiCount.textContent = kpis.length;
      if (faultCount) faultCount.textContent = faults.length;
      document.getElementById("ops-kpi-body").innerHTML = kpis.length ? kpis.map((kpi) => `<tr><td><span class="badge text-bg-secondary">${escape(kpi.component)}</span></td><td class="mono text-break">${escape(kpi.name)}</td><td class="mono text-end">${escape(kpi.value)}</td></tr>`).join("") : '<tr><td colspan="3" class="text-secondary text-center py-4">No gNB KPI samples received</td></tr>';
      document.getElementById("ops-fault-body").innerHTML = faults.length ? faults.map((fault) => `<tr><td><span class="badge sev-${escape(level(fault.severity).toLowerCase())}">${escape(level(fault.severity))}</span></td><td>${escape(fault.component)}</td><td class="mono small">${escape(fault.source)}</td><td>${escape(fault.problem)}</td><td class="mono small text-nowrap">${escape(time(fault.at))}</td></tr>`).join("") : '<tr><td colspan="5" class="text-success text-center py-4"><i class="bi bi-check-circle me-1"></i>No active gNB faults</td></tr>';
		  await loadLogs();
      const refreshError = document.getElementById("ops-refresh-error");
      if (refreshError) refreshError.classList.add("d-none");
    } catch (error) {
      if (!associationsRefreshed) {
        connectionRefreshFailed = true;
        renderConnectionMap();
      }
      button.title = error.message;
      button.classList.add("btn-danger");
      const refreshError = document.getElementById("ops-refresh-error");
      if (refreshError) {
        refreshError.textContent = `Refresh failed: ${error.message}. Displayed snapshots may be stale.`;
        refreshError.classList.remove("d-none");
      }
    } finally {
      operationsLoading = false;
      button.disabled = false;
      button.innerHTML = '<i class="bi bi-arrow-clockwise me-1"></i>Refresh';
    }
  };
  button.addEventListener("click", load);
	if (logFilters) {
		if (layerFilter) layerFilter.addEventListener("change", () => updateModuleOptions(false));
		const clearScopedFilters = () => {
			logFacets = null;
			if (layerFilter) replaceOptions(layerFilter, [], "All layers", false);
			if (moduleFilter) replaceOptions(moduleFilter, [], "All modules", false);
			for (const input of suggestionInputs) {
				input.value = "";
				document.getElementById(`ops-log-values-${input.dataset.logSuggestion}`).replaceChildren();
				document.getElementById(`ops-log-hint-${input.dataset.logSuggestion}`).textContent = "Refreshing choices…";
			}
		};
		let filterTimer;
		const scheduleLogLoad = (delay = 0) => {
			updateAdditionalCount();
			window.clearTimeout(filterTimer);
			filterTimer = window.setTimeout(() => loadLogs().catch((error) => {
				logError.textContent = error.message;
				logError.classList.remove("d-none");
			}), delay);
		};
		if (logRoleTabs) {
			for (const tab of logRoleTabs.querySelectorAll("[data-log-role]")) tab.addEventListener("click", () => {
				selectLogRole(tab.dataset.logRole);
				if (componentFilter) componentFilter.value = "";
				clearScopedFilters();
				scheduleLogLoad();
			});
		}
		if (componentFilter) componentFilter.addEventListener("change", () => {
			if (componentFilter.value) selectLogRole("");
			clearScopedFilters();
		});
		logFilters.addEventListener("submit", (event) => {
			event.preventDefault();
			scheduleLogLoad();
		});
		logFilters.addEventListener("change", () => scheduleLogLoad());
		logFilters.addEventListener("input", (event) => {
			if (event.target.matches("input[type='text'], input:not([type])")) scheduleLogLoad(350);
		});
		logFilters.addEventListener("reset", () => {
			selectLogRole("");
			scheduleLogLoad();
		});
	}
  const interval = Number(root.dataset.refreshMs);
  if (Number.isFinite(interval) && interval > 0) window.setInterval(load, interval);
  // Initialize controls immediately, including when entering directly on Logs.
  // Server-rendered choices are already usable before this request completes.
  load();
})();
