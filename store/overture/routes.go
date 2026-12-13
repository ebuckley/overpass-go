package overture

import (
	"github.com/ebuckley/overpass-go/datatypes"
	"github.com/ebuckley/overpass-go/store"
)

// BusRoutes imports bus relations and their members, preserving the original
// OSM IDs and member roles. It returns the count of missing source references.
func BusRoutes(source store.Transaction, sink store.Sink) int {
	routes := routeMembers{
		source: source, sink: sink,
		nodes: make(map[datatypes.ObjectID]bool), ways: make(map[datatypes.ObjectID]bool),
		relations: make(map[datatypes.ObjectID]bool),
	}
	for relation := range source.Relations(store.All()) {
		if relation.Tags["route"] == "bus" || relation.Tags["route_master"] == "bus" {
			routes.writeRelation(relation.ID)
		}
	}
	return routes.missing
}

type routeMembers struct {
	source                 store.Transaction
	sink                   store.Sink
	nodes, ways, relations map[datatypes.ObjectID]bool
	missing                int
}

func (r *routeMembers) writeNode(id datatypes.ObjectID) bool {
	if exists, seen := r.nodes[id]; seen {
		return exists
	}
	node, ok := r.source.NodeByID(id)
	ok = ok && id < FirstFeatureID
	r.nodes[id] = ok
	if ok {
		node.Tags = markOSM(node.Tags)
		r.sink.PutNode(node)
	}
	return ok
}

func (r *routeMembers) writeWay(id datatypes.ObjectID) bool {
	if exists, seen := r.ways[id]; seen {
		return exists
	}
	way, ok := r.source.WayByID(id)
	ok = ok && id < FirstFeatureID
	r.ways[id] = false
	if !ok {
		return false
	}
	for _, ref := range way.NodeRefs {
		if !r.writeNode(ref) {
			r.missing++
			return false
		}
	}
	way.Tags = markOSM(way.Tags)
	r.sink.PutWay(way)
	r.ways[id] = true
	return true
}

func (r *routeMembers) writeRelation(id datatypes.ObjectID) bool {
	if exists, seen := r.relations[id]; seen {
		return exists
	}
	relation, ok := r.source.RelationByID(id)
	ok = ok && id < FirstFeatureID
	r.relations[id] = ok
	if !ok {
		return false
	}
	members := make([]datatypes.RelationMember, 0, len(relation.Members))
	for _, member := range relation.Members {
		var found bool
		switch member.Type {
		case "node":
			found = r.writeNode(member.Ref)
		case "way":
			found = r.writeWay(member.Ref)
		case "relation":
			found = r.writeRelation(member.Ref)
		}
		if found {
			members = append(members, member)
		} else {
			r.missing++
		}
	}
	relation.Members, relation.Tags = members, markOSM(relation.Tags)
	r.sink.PutRelation(relation)
	return true
}

func markOSM(tags map[string]string) map[string]string {
	marked := make(map[string]string, len(tags)+1)
	for key, value := range tags {
		marked[key] = value
	}
	marked["source:dataset"] = "osm"
	return marked
}
