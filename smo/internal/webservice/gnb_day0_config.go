// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/flosch/pongo2/v6"

	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
	"github.com/mmt/mmt-studio-gnb/smo/internal/deploymentmanager"
	"github.com/mmt/mmt-studio-gnb/smo/internal/intent"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

// Registration-time O1 changes ("operator modifies at creation, before
// boot").
//
// The VNF package carries each VDU's initial O1 datastore; the SMO's catalog
// copy of the package is what the form shows and diffs against.

// day0O1FragmentOwner is the single fragment owner for registration-time
// O1 changes of one component target; re-submitting the form replaces it.
const day0O1FragmentOwner = "day0-o1"

// gnbComponentRoles are the gNB components the form carries, with the
// O-RAN NF role each topology role corresponds to (the role a VDU of the
// VNF package realizes).
var gnbComponentRoles = []struct {
	prefix       string
	role         topology.Role
	instanceRole string
}{
	{"cu_cp", topology.RoleOCUCP, deploymentmanager.RoleOCUCP},
	{"cu_up", topology.RoleOCUUP, deploymentmanager.RoleOCUUP},
	{"du", topology.RoleODU, deploymentmanager.RoleODU},
}

// instanceRoleFor maps a topology role onto the NF role.
func instanceRoleFor(role topology.Role) string {
	for _, spec := range gnbComponentRoles {
		if spec.role == role {
			return spec.instanceRole
		}
	}
	return ""
}

// topologyRoleFor maps an NF role onto the topology role.
func topologyRoleFor(instanceRole string) (topology.Role, bool) {
	for _, spec := range gnbComponentRoles {
		if spec.instanceRole == instanceRole {
			return spec.role, true
		}
	}
	return "", false
}

// vduByRole returns the package VDU realizing the NF role of `role`.
func vduByRole(pkg deploymentmanager.Package, role topology.Role) (deploymentmanager.VDU, bool) {
	return pkg.VduByRole(instanceRoleFor(role))
}

// day0O1Template returns the initial O1 datastore of the VDU with the
// given role, pretty-printed for the editor.
func day0O1Template(pkg deploymentmanager.Package, role topology.Role) (string, bool) {
	vdu, ok := vduByRole(pkg, role)
	if !ok {
		return "", false
	}
	datastore, err := pkg.O1Datastore(vdu.VduID)
	if err != nil || len(datastore) == 0 {
		return "", false
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, datastore, "", "  "); err != nil {
		return "", false
	}
	return pretty.String(), true
}

type day0O1Document struct {
	prefix      string
	target      string
	patch       []byte
	changed     bool
	hadFragment bool
	written     bool
}

// day0O1DocumentsFromForm validates each posted O1 document against the
// package's initial datastore and computes the sparse patch to store.
// An empty field means "the datastore, unchanged" and stores nothing.
func (s *Server) day0O1DocumentsFromForm(r *http.Request, pkg deploymentmanager.Package, components []topology.Component) ([]day0O1Document, error) {
	byRole := make(map[topology.Role]topology.Component, len(components))
	for _, component := range components {
		byRole[component.Role] = component
	}
	docs := make([]day0O1Document, 0, len(gnbComponentRoles))
	for _, spec := range gnbComponentRoles {
		posted := strings.TrimSpace(r.PostFormValue(spec.prefix + "_o1_document"))
		component, ok := byRole[spec.role]
		if !ok || posted == "" {
			continue
		}
		template, ok := day0O1Template(pkg, spec.role)
		if !ok {
			return nil, fmt.Errorf("%s O1 document: VNFD %q carries no initial O1 datastore for role %s", spec.prefix, pkg.VnfdID, spec.instanceRole)
		}
		patch, changed, err := intent.Delta([]byte(template), []byte(posted))
		if err != nil {
			return nil, fmt.Errorf("%s O1 document: %w", spec.prefix, err)
		}
		doc := day0O1Document{prefix: spec.prefix, target: component.ID, patch: patch, changed: changed}
		if s.deps.Intent != nil {
			_, doc.hadFragment = s.deps.Intent.GetFragment(component.ID, day0O1FragmentOwner)
		}
		if changed && s.deps.Intent == nil {
			return nil, errors.New(spec.prefix + " O1 document differs from the initial datastore but the intent store is disabled")
		}
		docs = append(docs, doc)
	}
	return docs, nil
}

// storeDay0O1Documents persists the changed documents as day0-o1 fragments
// and removes the fragment of a document reverted to the datastore.
func (s *Server) storeDay0O1Documents(r *http.Request, docs []day0O1Document) error {
	actor := auth.PrincipalFromContext(r.Context()).Username
	if actor == "" {
		actor = "operator"
	}
	source := r.URL.Path + " O1 document"
	for i := range docs {
		doc := &docs[i]
		if doc.changed {
			if _, err := s.deps.Intent.PutFragment(doc.target, intent.FragmentUpdate{
				Owner: day0O1FragmentOwner, Domain: intent.DomainOperatorDocument,
				Body: string(doc.patch), Mode: intent.FragmentReplace,
				ExpectedRevision: s.deps.Intent.Revision(doc.target), Actor: actor, Source: source,
			}); err != nil {
				return fmt.Errorf("%s O1 document: %w", doc.prefix, err)
			}
			doc.written = true
			continue
		}
		if doc.hadFragment {
			if _, err := s.deps.Intent.DeleteFragment(doc.target, day0O1FragmentOwner, actor, source, s.deps.Intent.Revision(doc.target)); err != nil {
				return fmt.Errorf("%s O1 document: remove stored changes: %w", doc.prefix, err)
			}
		}
	}
	return nil
}

// rollbackDay0O1Documents removes the fragments this request created when
// the topology commit that they belong to did not happen.
func (s *Server) rollbackDay0O1Documents(r *http.Request, docs []day0O1Document) {
	actor := auth.PrincipalFromContext(r.Context()).Username
	if actor == "" {
		actor = "operator"
	}
	for _, doc := range docs {
		if !doc.written || doc.hadFragment {
			continue
		}
		if _, err := s.deps.Intent.DeleteFragment(doc.target, day0O1FragmentOwner, actor, r.URL.Path+" rollback", s.deps.Intent.Revision(doc.target)); err != nil {
			s.log.Warnf("[topology] gNB O1 document rollback for %s: %v", doc.target, err)
		}
	}
}

// day0O1FormContext fills the editable O1 document of one component: the
// initial datastore on creation, or the datastore with the stored day-0
// changes applied on edit, plus the stored patch for display.
func (s *Server) day0O1FormContext(ctx pongo2.Context, prefix string, pkg deploymentmanager.Package, target string, role topology.Role) {
	template, ok := day0O1Template(pkg, role)
	if !ok {
		return
	}
	if vdu, ok := vduByRole(pkg, role); ok {
		ctx[prefix+"_vdu_id"] = vdu.VduID
		ctx[prefix+"_vdu_role"] = vdu.Role
	}
	ctx[prefix+"_o1_template"] = template
	ctx[prefix+"_o1_document"] = template
	if s.deps.Intent == nil || target == "" {
		return
	}
	fragment, ok := s.deps.Intent.GetFragment(target, day0O1FragmentOwner)
	if !ok {
		return
	}
	ctx[prefix+"_o1_delta"] = fragment.Body
	merged, err := intent.ApplyDelta([]byte(template), []byte(fragment.Body))
	if err != nil {
		s.log.Warnf("[topology] stored day-0 O1 changes for %s do not apply to the initial datastore: %v", target, err)
		return
	}
	ctx[prefix+"_o1_document"] = string(merged)
}
