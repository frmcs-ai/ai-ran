// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

// builtinTemplates are pongo2 templates compiled into the binary so
// the webservice is usable without deploying the templates directory.
// They are deliberately minimal — production installs override each
// by dropping a same-name file into TemplateDir.
var builtinTemplates = map[string]string{
	"dashboard.html": `<!DOCTYPE html>
<html><head><title>gNB Dashboard</title>
<link rel="stylesheet" href="/static/bootstrap/bootstrap.min.css"></head>
<body><div class="container py-4">
<h1>gNB Dashboard</h1>
<h3>Cell</h3>
<table class="table table-sm">
<tr><td>Active UEs</td><td>{{ cell.ActiveUEs }}</td></tr>
<tr><td>DRBs in use</td><td>{{ cell.DRBInUse }} / {{ cell.DRBBudget }}</td></tr>
<tr><td>PRB estimate</td><td>{{ cell.PRBEstimate }} / {{ cell.PRBCeiling }}</td></tr>
</table>
<h3>Active alarms ({{ alarms|length }})</h3>
<ul>{% for a in alarms %}<li>[{{ a.Severity }}] {{ a.AlarmType }} — {{ a.SpecificProblem }}</li>{% endfor %}</ul>
<h3>PM counters</h3>
<table class="table table-sm"><thead><tr><th>Name</th><th>MOC</th><th>DN</th><th>Value</th></tr></thead><tbody>
{% for s in pm %}<tr><td>{{ s.Name }}</td><td>{{ s.MOC }}</td><td>{{ s.DN }}</td><td>{{ s.Value }}</td></tr>{% endfor %}
</tbody></table>
<p><a href="/config">O1 configuration</a> · <a href="/local-config/">Local startup configuration</a> · <a href="/cm">CM (raw)</a> · <a href="/pm">PM</a> · <a href="/fm">FM</a> · <a href="/ue">UE</a> · <a href="/logs">Logs</a> · <a href="/dataplane">Data path</a> · <a href="/setup">Setup</a></p>
</div><script src="/static/field-completion.js"></script></body></html>`,

	"cm.html": `<!DOCTYPE html>
<html><head><title>CM {{ moc }}/{{ dn }}</title>
<link rel="stylesheet" href="/static/bootstrap/bootstrap.min.css"></head>
<body><div class="container py-4">
<h1>Configuration — {{ moc }} / {{ dn }}</h1>
<table class="table table-sm"><thead><tr><th>Attr</th><th>Value</th></tr></thead><tbody>
{% for r in rows %}<tr><td>{{ r.Attr }}</td><td><code>{{ r.Value }}</code></td></tr>{% endfor %}
</tbody></table>
<h3>Set attribute</h3>
<form method="post" action="/cm">
<input type="hidden" name="moc" value="{{ moc }}">
<input type="hidden" name="dn" value="{{ dn }}">
<div class="row g-2">
<div class="col"><input class="form-control" name="attr" data-complete-placeholder placeholder="maxUEs" required></div>
<div class="col"><input class="form-control" name="value" placeholder="JSON or int or string" required></div>
<div class="col-auto"><button class="btn btn-primary">Set</button></div>
</div></form>
<p class="mt-3"><a href="/">&larr; dashboard</a></p>
</div><script src="/static/field-completion.js"></script></body></html>`,

	"pm.html": `<!DOCTYPE html>
<html><head><title>PM</title>
<link rel="stylesheet" href="/static/bootstrap/bootstrap.min.css"></head>
<body><div class="container py-4">
<h1>Performance counters</h1>
<table class="table table-sm"><thead><tr><th>Name</th><th>MOC</th><th>DN</th><th>Value</th><th>Updated</th></tr></thead><tbody>
{% for s in samples %}<tr><td>{{ s.Name }}</td><td>{{ s.MOC }}</td><td>{{ s.DN }}</td><td>{{ s.Value }}</td><td>{{ s.UpdatedAt }}</td></tr>{% endfor %}
</tbody></table>
<p><a href="/pm.json">JSON</a> · <a href="/pm/periods">Periods</a> · <a href="/">&larr; dashboard</a></p>
</div><script src="/static/field-completion.js"></script></body></html>`,

	"pm_periods.html": `<!DOCTYPE html>
<html><head><title>PM periods — {{ name }}</title>
<link rel="stylesheet" href="/static/bootstrap/bootstrap.min.css"></head>
<body><div class="container py-4">
<h1>PM periods — {{ name }}</h1>
<p>MOC: {{ moc }} · DN: {{ dn }}</p>
<table class="table table-sm"><thead><tr><th>Start</th><th>End</th><th>Value</th><th>Δ</th></tr></thead><tbody>
{% for b in buckets %}<tr><td>{{ b.Start }}</td><td>{{ b.End }}</td><td>{{ b.Value }}</td><td>{{ b.Delta }}</td></tr>{% endfor %}
</tbody></table>
<p><a href="/pm">&larr; PM</a> · <a href="/">dashboard</a></p>
</div><script src="/static/field-completion.js"></script></body></html>`,

	"fm.html": `<!DOCTYPE html>
<html><head><title>FM</title>
<link rel="stylesheet" href="/static/bootstrap/bootstrap.min.css"></head>
<body><div class="container py-4">
<h1>Active alarms</h1>
<table class="table table-sm"><thead><tr><th>ID</th><th>MOC</th><th>DN</th><th>Type</th><th>Severity</th><th>Cause</th><th></th></tr></thead><tbody>
{% for a in alarms %}<tr>
<td>{{ a.ID }}</td><td>{{ a.MOC }}</td><td>{{ a.DN }}</td>
<td>{{ a.AlarmType }}</td><td>{{ a.Severity }}</td><td>{{ a.ProbableCause }}</td>
<td>
  <form method="post" action="/fm/clear" style="display:inline">
    <input type="hidden" name="moc" value="{{ a.MOC }}">
    <input type="hidden" name="dn" value="{{ a.DN }}">
    <input type="hidden" name="alarm_type" value="{{ a.AlarmType }}">
    <button class="btn btn-sm btn-outline-danger">Clear</button>
  </form>
</td></tr>{% endfor %}
</tbody></table>
<p><a href="/">&larr; dashboard</a></p>
</div><script src="/static/field-completion.js"></script></body></html>`,

	"ue.html": `<!DOCTYPE html>
<html><head><title>UE contexts</title>
<link rel="stylesheet" href="/static/bootstrap/bootstrap.min.css"></head>
<body><div class="container py-4">
<h1>UE contexts</h1>
<table class="table table-sm"><thead><tr><th>UE ID</th><th>State</th><th>C-RNTI</th><th>Sec</th></tr></thead><tbody>
{% for u in ues %}<tr><td>{{ u.UEID }}</td><td>{{ u.State }}</td><td>{{ u.CRNTI }}</td><td>{{ u.Security }}</td></tr>{% endfor %}
</tbody></table>
<p><a href="/">&larr; dashboard</a></p>
</div><script src="/static/field-completion.js"></script></body></html>`,

	"config_index.html": `<!DOCTYPE html>
<html><head><title>Configuration</title>
<link rel="stylesheet" href="/static/bootstrap/bootstrap.min.css"></head>
<body><div class="container py-4">
<h1>Configuration</h1>
{% if read_only %}<div class="alert alert-warning">External OSS/BSS authoritative — all forms read-only.</div>{% endif %}
<p class="text-muted">Every required CM attribute is reachable from one of these groups.</p>
<div class="row row-cols-1 row-cols-md-2 g-3">
{% for g in groups %}
<div class="col">
  <div class="card h-100">
    <div class="card-header"><strong>{{ g.Name }}</strong></div>
    <ul class="list-group list-group-flush">
      {% for m in g.Modules %}
      <li class="list-group-item">
        <a href="/config/{{ m.Name }}"><strong>{{ m.Label }}</strong></a><br>
        <small class="text-muted">{{ m.Help }}</small><br>
        <small><code>{{ m.Name }}</code> · example DN <code>{{ m.DNHint }}</code></small>
      </li>
      {% endfor %}
    </ul>
  </div>
</div>
{% endfor %}
</div>
<p class="mt-3"><a href="/">&larr; dashboard</a></p>
</div><script src="/static/field-completion.js"></script></body></html>`,

	"config_moc.html": `<!DOCTYPE html>
<html><head><title>{{ moc.Label }}</title>
<link rel="stylesheet" href="/static/bootstrap/bootstrap.min.css"></head>
<body><div class="container py-4">
<h1>{{ moc.Label }} <small class="text-muted">({{ moc.Name }})</small></h1>
<p>{{ moc.Help }}</p>
<h3>Configured instances</h3>
{% if dns %}
<ul>{% for d in dns %}<li><a href="/config/{{ moc.Name }}/{{ d|urlencode }}"><code>{{ d }}</code></a></li>{% endfor %}</ul>
{% else %}<p class="text-muted">No instances configured yet.</p>{% endif %}

<h3>Open / create an instance</h3>
<form method="get" action="/config/{{ moc.Name }}/__placeholder__" onsubmit="this.action='/config/{{ moc.Name }}/'+encodeURIComponent(this.dn.value); return true">
  <div class="row g-2">
    <div class="col"><input class="form-control" name="dn" data-complete-placeholder placeholder="{{ moc.DNHint }}" required></div>
    <div class="col-auto"><button class="btn btn-primary" {% if read_only %}disabled{% endif %}>Open</button></div>
  </div>
</form>
<p class="mt-3"><a href="/config">&larr; modules</a> · <a href="/">dashboard</a></p>
</div><script src="/static/field-completion.js"></script></body></html>`,

	"config_edit.html": `<!DOCTYPE html>
<html><head><title>{{ moc.Name }} / {{ dn }}</title>
<link rel="stylesheet" href="/static/bootstrap/bootstrap.min.css"></head>
<body><div class="container py-4">
<h1>{{ moc.Label }}</h1>
<p class="text-muted">DN <code>{{ dn }}</code> · module <code>{{ moc.Name }}</code></p>
{% if read_only %}<div class="alert alert-warning">External OSS/BSS authoritative — form submit disabled.</div>{% endif %}
<form method="post" action="/config/{{ moc.Name }}/{{ dn|urlencode }}">
{% for sec in sections %}
<div class="card mb-3">
  <div class="card-header"><strong>{{ sec.Section }}</strong></div>
  <div class="card-body p-0">
    <table class="table table-sm mb-0"><tbody>
    {% for r in sec.Rows %}
    <tr>
      <td style="width:40%">
        <label class="form-label mb-0">{{ r.Field.Label }}{% if r.Field.Required %} <span class="text-danger">*</span>{% endif %}</label><br>
        <small class="text-muted"><code>{{ r.Field.Attr }}</code>{% if r.Field.Help %} — {{ r.Field.Help }}{% endif %}</small>
      </td>
      <td>
        {% if r.Field.Kind == 6 %}
          <select class="form-control" name="{{ r.Field.Attr }}"{% if r.Field.Required %} required{% endif %}>
            <option value=""{% if not r.Value %} selected{% endif %}>— unset —</option>
            {% for v in r.Field.Values %}<option value="{{ v }}"{% if v == r.Value %} selected{% endif %}>{{ v }}</option>{% endfor %}
          </select>
        {% elif r.Field.Kind == 3 %}
          <select class="form-control" name="{{ r.Field.Attr }}">
            <option value=""{% if r.Value == "" %} selected{% endif %}>— unset —</option>
            <option value="true"{% if r.Value == "true" %} selected{% endif %}>true</option>
            <option value="false"{% if r.Value == "false" %} selected{% endif %}>false</option>
          </select>
        {% else %}
          <input class="form-control" name="{{ r.Field.Attr }}" value="{{ r.Value }}"{% if r.Field.Required %} required{% endif %}>
        {% endif %}
      </td>
    </tr>
    {% endfor %}
    </tbody></table>
  </div>
</div>
{% endfor %}
<button class="btn btn-primary" {% if read_only %}disabled{% endif %}>Commit</button>
</form>
<form method="post" action="/config/{{ moc.Name }}/{{ dn|urlencode }}/delete" class="mt-3" onsubmit="return confirm('Delete every attribute on {{ dn }}?')">
  <button class="btn btn-outline-danger" {% if read_only %}disabled{% endif %}>Delete this DN</button>
</form>
<p class="mt-3"><a href="/config/{{ moc.Name }}">&larr; {{ moc.Name }}</a> · <a href="/config">modules</a> · <a href="/">dashboard</a></p>
</div><script src="/static/field-completion.js"></script></body></html>`,

	"dataplane.html": `<!DOCTYPE html>
<html><head><title>Data path</title>
<link rel="stylesheet" href="/static/bootstrap/bootstrap.min.css"></head>
<body><div class="container py-4">
<h1>Data-path mempool sizing</h1>
<p class="text-muted">
Derived from the per-cell config (MaxUEs × DRBBudget × PRBCeiling)
using the explicit engineering capacities supplied to the O-DU build in
<code>gnb_mempool_sizing.h</code>; these are not 3GPP defaults.
Buffers are <strong>preallocated at boot</strong> — zero malloc on the hot path.
</p>
<p>
Data path: {% if ealRunning %}<span class="badge bg-success">DPDK (rte_mbuf / rte_ring)</span>{% else %}<span class="badge bg-secondary">Heap backend</span>{% endif %}
· Grand total: <strong>{{ grandTotal }}</strong> bytes across every cell
</p>
<table class="table table-sm">
<thead><tr>
<th>Cell DN</th>
<th>MaxUEs</th>
<th>DRBBudget</th>
<th>RLC</th>
<th>PDCP</th>
<th>Sched</th>
<th>nFAPI</th>
<th>Margin</th>
<th>Total mbufs</th>
<th>Bytes</th>
</tr></thead>
<tbody>
{% for r in rows %}
<tr>
  <td><code>{{ r.DN }}</code></td>
  <td>{{ r.Sizing.MaxUEs }}</td>
  <td>{{ r.Sizing.DRBBudget }}</td>
  <td>{{ r.Breakdown.RLCInflight }}</td>
  <td>{{ r.Breakdown.PDCPReorder }}</td>
  <td>{{ r.Breakdown.SchedRings }}</td>
  <td>{{ r.Breakdown.NFAPIRings }}</td>
  <td>{{ r.Breakdown.Margin }}</td>
  <td><strong>{{ r.Breakdown.Total }}</strong></td>
  <td>{{ r.BytesTotal }}</td>
</tr>
{% endfor %}
</tbody>
</table>
<p class="mt-3 text-muted"><small>
Per-mbuf envelope: {{ 128 }} B headroom + 16 KB dataroom + overhead.
Hugepage budget (run.sh default): 512 × 2 MB = 1 GB.
Dimensioning details: <code>c/include/common/gnb_mempool_sizing.h</code>.
</small></p>
<p><a href="/">&larr; dashboard</a></p>
</div><script src="/static/field-completion.js"></script></body></html>`,

	"logs.html": `<!DOCTYPE html>
<html><head><title>Logs — DU</title>
<link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/bootstrap@5.3.0/dist/css/bootstrap.min.css">
<style>
.lvl-INFO  { background:#cce5ff; color:#004085; }
.lvl-WARN  { background:#fff3cd; color:#856404; }
.lvl-ERROR { background:#f8d7da; color:#721c24; }
.lvl-DEBUG { background:#e2e3e5; color:#383d41; }
.badge-lvl { padding:2px 8px; border-radius:3px; font-size:11px;
             font-weight:500; font-family:monospace; }
.btn-clear { font-size:12px; }
.file-bar  { background:#f0f3f6; padding:8px 12px; border-radius:4px;
             font-size:13px; }
.empty { color:#6c757d; padding:24px; text-align:center; font-style:italic; }
</style></head>
<body><div class="container-fluid py-3">
<div class="d-flex justify-content-between align-items-center mb-3">
  <h2 class="h4 mb-0">Logs ({{ entries|length }} of {{ limit }})</h2>
  <div class="d-flex gap-2">
    <div class="btn-group btn-group-sm" role="group">
      <a class="btn btn-outline-secondary" href="?limit=50">50</a>
      <a class="btn btn-outline-secondary" href="?limit=200">200</a>
      <a class="btn btn-outline-secondary" href="?limit=1000">1000</a>
    </div>
    <a class="btn btn-sm btn-outline-warning" href="/local-config/log-storage/">Clear / manage logs</a>
  </div>
</div>
{% if file_path %}
<div class="file-bar d-flex justify-content-between mb-3">
  <div>Disk file: <code>{{ file_path }}</code> · {{ file_size }} bytes</div>
  <div class="text-muted"><code>tail -f {{ file_path }}</code></div>
</div>
{% endif %}
<form method="GET" class="d-flex gap-2 mb-3">
  <input type="hidden" name="limit" value="{{ limit }}">
  <select name="module" class="form-select form-select-sm" style="max-width:200px">
    <option value="">All modules</option>
    {% for m in modules %}
    <option value="{{ m }}" {% if m == filterModule %}selected{% endif %}>{{ m }}</option>
    {% endfor %}
  </select>
  <select name="level" class="form-select form-select-sm" style="max-width:160px">
    <option value="">All levels</option>
    <option value="DEBUG" {% if filterLevel == "DEBUG" %}selected{% endif %}>DEBUG</option>
    <option value="INFO"  {% if filterLevel == "INFO"  %}selected{% endif %}>INFO</option>
    <option value="WARN"  {% if filterLevel == "WARN"  %}selected{% endif %}>WARN</option>
    <option value="ERROR" {% if filterLevel == "ERROR" %}selected{% endif %}>ERROR</option>
  </select>
  <button type="submit" class="btn btn-sm btn-primary">Filter</button>
  {% if filterModule or filterLevel %}
  <a href="?limit={{ limit }}" class="btn btn-sm btn-outline-secondary">Clear filters</a>
  {% endif %}
</form>
{% if entries %}
<table class="table table-sm table-hover">
  <thead><tr><th>At</th><th>Level</th><th>Module</th><th>Message</th></tr></thead>
  <tbody>
    {% for e in entries %}
    <tr>
      <td><code class="small">{{ e.at }}</code></td>
      <td><span class="badge-lvl lvl-{{ e.level }}">{{ e.level }}</span></td>
      <td><code class="small">{{ e.module }}</code></td>
      <td>{{ e.message }}</td>
    </tr>
    {% endfor %}
  </tbody>
</table>
{% else %}
<div class="empty">No log entries to display{% if filterModule or filterLevel %} for the current filter{% endif %}.</div>
{% endif %}
<p class="mt-3"><a href="/">&larr; dashboard</a></p>
</div><script src="/static/field-completion.js"></script></body></html>`,

	"setup.html": `<!DOCTYPE html>
<html><head><title>gNB Setup</title>
<link rel="stylesheet" href="/static/bootstrap/bootstrap.min.css"></head>
<body><div class="container py-4">
<h1>First-boot setup</h1>
{% if already %}<div class="alert alert-warning">A cell is already configured — submitting overwrites it.</div>{% endif %}
{% if read_only %}<div class="alert alert-danger">External OSS/BSS is authoritative — form disabled.</div>{% endif %}
<form method="post" action="/setup" {% if read_only %}onsubmit="return false"{% endif %}>
<div class="row g-2 mb-2">
<div class="col"><label>DN</label><input class="form-control" name="dn" value="{{ defaults.dn }}" required></div>
<div class="col"><label>PCI</label><input class="form-control" type="number" name="pci" value="{{ defaults.pci }}" required></div>
<div class="col"><label>Cell ID</label><input class="form-control" type="number" name="cell_id" value="{{ defaults.cell_id }}" required></div>
<div class="col"><label>TAC</label><input class="form-control" type="number" name="tac" value="{{ defaults.tac }}" required></div>
</div>
<div class="row g-2 mb-2">
<div class="col"><label>MCC</label><input class="form-control" name="mcc" value="{{ defaults.mcc }}" required></div>
<div class="col"><label>MNC</label><input class="form-control" name="mnc" value="{{ defaults.mnc }}" required></div>
<div class="col"><label>SCS kHz</label><input class="form-control" type="number" name="scs" value="{{ defaults.scs }}" required></div>
<div class="col"><label>NR band</label><input class="form-control" type="number" name="band" value="{{ defaults.band }}" required></div>
</div>
<div class="row g-2 mb-3">
<div class="col"><label>DL BW PRB</label><input class="form-control" type="number" name="dl_bw_prb" value="{{ defaults.dl_bw_prb }}" required></div>
<div class="col"><label>UL BW PRB</label><input class="form-control" type="number" name="ul_bw_prb" value="{{ defaults.ul_bw_prb }}" required></div>
<div class="col"><label>SI period (ms)</label><input class="form-control" type="number" name="si_period_ms" value="{{ defaults.si_period_ms }}" required></div>
</div>
<button class="btn btn-primary" {% if read_only %}disabled{% endif %}>Commit</button>
</form>
<p class="mt-3"><a href="/">&larr; dashboard</a></p>
</div><script src="/static/field-completion.js"></script></body></html>`,
}
