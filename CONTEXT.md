# Overpass Query Execution

This context interprets Overpass queries against OpenStreetMap data. It names
the query parts, source data, intermediate results, and spatial values that the
engine works with.

## Query Language

**Query**:
A request written in Overpass QL or Overpass XML that selects, transforms, or
outputs data.

**Statement**:
An executable part of a query. Statements can contain other statements and can
read or produce sets.

**Criterion**:
A clause that restricts the OSM elements selected by a query statement.
_Avoid_: Condition, predicate

**Evaluator**:
An expression that computes a string or geometry value in a query context.
_Avoid_: Statement, criterion

**Current Element**:
The element that supplies the context for one evaluator invocation. An
evaluator can also run without a current element.
_Avoid_: Current version

**Aggregator**:
An evaluator that combines values from the elements of a named set into one
value.

**Geometry Evaluator**:
An evaluator whose value is a geometry rather than a string.

**Property**:
A value assigned while a query constructs a derived element. A property can
set a tag, identity, type, or geometry.
_Avoid_: Tag

## Source Data

**OSM Element**:
A node, way, or relation from OpenStreetMap, identified by its kind and numeric
ID.
_Avoid_: Object

**Node**:
An OSM element that represents one geographic coordinate.

**Way**:
An OSM element that contains an ordered sequence of node references.

**Relation**:
An OSM element that contains ordered member references, each with a member kind
and role.

**Member**:
A reference contained by a way or relation. A way member is a node reference;
a relation member also has a kind and role.

**Tag**:
A key-value property attached to an OSM element, area value, or derived
element.

**Element Version**:
One recorded state of an OSM element in its edit history.

**Current Version**:
The latest available version of an OSM element.
_Avoid_: Current element

**Historical Version**:
An element version that precedes the current version.
_Avoid_: Attic data

**Element Metadata**:
Information that describes an element version, such as its version number,
timestamp, and contributing user.

## Query Results

**Set**:
A query result that can contain OSM elements, area values, and derived
elements.
_Avoid_: Collection, result list

**Named Set**:
A set bound to a query-visible name so that later statements can refer to it.
_Avoid_: Variable

**Input Set**:
The set from which a statement reads its input.
_Avoid_: Result set

**Result Set**:
The set that a statement produces.
_Avoid_: Input set

**Derived Element**:
An element created by a query rather than read from OpenStreetMap. It has a
type name and can have tags and geometry.
_Avoid_: OSM element, synthetic element

**Geometry**:
A spatial value such as a point, line string, polygon, or collection of other
geometries.

## Areas

**Area**:
A spatial region whose boundary consists of one or more closed rings.

**Area Value**:
A query-local representation of an area that can be stored in a named set.
_Avoid_: Prepared area, implicit area

**Implicit Area**:
An area interpreted directly from a closed way during query execution. It has
no separate area identity.
_Avoid_: Prepared area

**Prepared Area**:
An area represented separately from its source OSM elements and addressable as
an area in its own right.
_Avoid_: Implicit area, closed way
