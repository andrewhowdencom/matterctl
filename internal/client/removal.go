package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/andrewhowdencom/matterctl/internal/api"
)

func (c *Client) Remove(ctx context.Context, id api.NodeID) (result api.RemovalResult, err error) {
	if canonical, err := api.ParseNodeID(string(id)); err != nil || canonical != id {
		return result, api.ErrInvalidRequest
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	err = c.requestJSON(ctx, "remove-device", http.MethodDelete, api.DevicesPath+"/"+string(id), nil, nil, &result, api.RemovalTimeout+5*time.Second)
	if err == nil && (result.NodeID != id || result.ConfirmedAt.IsZero()) {
		err = errors.New("invalid matterctl removal response")
	}
	if err == nil {
		return result, nil
	}
	var failure responseError
	if errors.As(err, &failure) {
		switch failure.code {
		case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusServiceUnavailable:
			return api.RemovalResult{}, err
		case http.StatusGatewayTimeout:
			return api.RemovalResult{}, fmt.Errorf("%w (HTTP %d)", api.ErrRemovalUnknown, failure.code)
		}
	}
	return api.RemovalResult{}, errors.Join(api.ErrRemovalUnknown, err)
}
