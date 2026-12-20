package configbundle

import "fmt"

// validateReferences checks that every reference points from an existing
// Automation node field to an Agent resource in the same bundle, and that the
// source config field is a null placeholder rather than a source UUID.
func validateReferences(b *Bundle) Errors {
	var errs Errors
	seenFrom := make(map[string]int, len(b.References))
	for i, ref := range b.References {
		path := fmt.Sprintf("references[%d]", i)
		if prev, dup := seenFrom[ref.From]; dup {
			errs = append(errs, errf(path+".from", "duplicate reference for %q, also at references[%d]", ref.From, prev))
		} else {
			seenFrom[ref.From] = i
		}
		location, err := ParseReferenceLocation(ref.From)
		if err != nil {
			errs = append(errs, errf(path+".from", "%v", err))
			continue
		}
		targetKey, err := ParseReferenceTarget(ref.To)
		if err != nil {
			errs = append(errs, errf(path+".to", "%v", err))
			continue
		}
		target := findResource(b, targetKey)
		if target == nil {
			errs = append(errs, errf(path+".to", "target resource %q does not exist in this bundle", targetKey))
		} else if target.Kind != KindAgent {
			errs = append(errs, errf(path+".to", "target resource %q must be an agent", targetKey))
		}
		from := findResource(b, location.ResourceKey)
		if from == nil {
			errs = append(errs, errf(path+".from", "resource %q does not exist in this bundle", location.ResourceKey))
			continue
		}
		if from.Kind != KindAutomation {
			errs = append(errs, errf(path+".from", "resource %q must be an automation", location.ResourceKey))
			continue
		}
		node := findAutomationNode(from, location.NodeKey)
		if node == nil {
			errs = append(errs, errf(path+".from", "node %q does not exist on %q", location.NodeKey, location.ResourceKey))
			continue
		}
		config, err := DecodeJSONConfig(node.Config)
		if err != nil {
			errs = append(errs, errf(path+".from", "node config is not an object: %v", err))
			continue
		}
		value, ok := GetJSONPointer(config, location.Path)
		if !ok {
			errs = append(errs, errf(path+".from", "field %q does not exist in node config", ref.From))
		} else if value != nil {
			errs = append(errs, errf(path+".from", "field %q must be null for a reference", ref.From))
		}
	}
	return errs
}

func findAutomationNode(resource *Resource, nodeKey string) *AutomationNode {
	for i := range resource.Spec.Nodes {
		if resource.Spec.Nodes[i].Key == nodeKey {
			return &resource.Spec.Nodes[i]
		}
	}
	return nil
}
