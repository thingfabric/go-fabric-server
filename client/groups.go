// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

package client

import (
	"context"
	"encoding/hex"
	"fmt"
	"strconv"
)

// The groups the controller sends to (docs/protocol.md §Groups). A write to a
// group is [Client.WriteAttribute] with the Group Node ID and "*" as the
// endpoint; its result is nil.

// The address policies of a [Group].
const (
	// GroupAddressPerGroup is the group's own multicast address, the default.
	GroupAddressPerGroup = "PerGroup"
	// GroupAddressIANA is the one address all such groups share.
	GroupAddressIANA = "IanaAddr"
)

// GroupEpoch is one epoch key of a group's key set and the time it starts,
// in microseconds.
type GroupEpoch struct {
	Key       []byte
	StartTime uint64
}

// Group is what set_group states.
type Group struct {
	GroupID  uint16
	KeySetID uint16
	// Epochs are the key set's one to three epochs, by start time.
	Epochs []GroupEpoch
	// KeySecurityPolicy is "TrustFirst" ("", the default) or "CacheAndSync".
	KeySecurityPolicy string
	// AddressPolicy is [GroupAddressPerGroup] ("", the default) or
	// [GroupAddressIANA].
	AddressPolicy string
}

// GroupInfo is an entry of get_groups: a group without its keys.
type GroupInfo struct {
	GroupID           uint16  `json:"group_id"`
	KeySetID          uint16  `json:"key_set_id"`
	KeySecurityPolicy string  `json:"key_security_policy"`
	EpochStartTime0   uint64  `json:"epoch_start_time0"`
	EpochStartTime1   *uint64 `json:"epoch_start_time1,omitempty"`
	EpochStartTime2   *uint64 `json:"epoch_start_time2,omitempty"`
	AddressPolicy     string  `json:"address_policy"`
}

// SetGroup is set_group: the controller keeps g in place of what it held for
// the group.
func (c *Client) SetGroup(ctx context.Context, g Group) error {
	if len(g.Epochs) > 3 {
		return fmt.Errorf("client: set_group: %d epochs, a key set has at most 3", len(g.Epochs))
	}
	args := map[string]any{"group_id": g.GroupID, "key_set_id": g.KeySetID}
	for i, e := range g.Epochs {
		slot := strconv.Itoa(i)
		args["epoch_key"+slot], args["epoch_start_time"+slot] = hex.EncodeToString(e.Key), e.StartTime
	}
	if g.KeySecurityPolicy != "" {
		args["key_security_policy"] = g.KeySecurityPolicy
	}
	if g.AddressPolicy != "" {
		args["address_policy"] = g.AddressPolicy
	}
	return c.Call(ctx, "set_group", args, nil)
}

// RemoveGroup is remove_group.
func (c *Client) RemoveGroup(ctx context.Context, groupID uint16) error {
	return c.Call(ctx, "remove_group", map[string]any{"group_id": groupID}, nil)
}

// GetGroups is get_groups.
func (c *Client) GetGroups(ctx context.Context) ([]GroupInfo, error) {
	return call[[]GroupInfo](ctx, c, "get_groups", nil)
}

// GroupCommand is device_command to a group, named by its Group Node ID: nil
// means that the command left, no member answers one.
func (c *Client) GroupCommand(ctx context.Context, groupNodeID uint64, cluster uint32, command string, payload any) error {
	if payload == nil {
		payload = map[string]any{}
	}
	return c.Call(ctx, "device_command", map[string]any{
		"node_id": groupNodeID, "cluster_id": cluster, "command_name": command, "payload": payload,
	}, nil)
}
