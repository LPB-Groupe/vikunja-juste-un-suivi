// Vikunja is a to-do list application to facilitate your life.
// Copyright 2018-present Vikunja and contributors. All rights reserved.
// Ajout Juste un suivi, Le Poisson Barbu, 2026.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.
package webtests

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"code.vikunja.io/api/pkg/db"
	"code.vikunja.io/api/pkg/models"
	"code.vikunja.io/api/pkg/modules/auth"
	"code.vikunja.io/api/pkg/user"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Le refus vu de l'API : 403 et rien d'écrit, par mot de passe comme par jeton.
func TestJusAgents(t *testing.T) {
	e, err := setupTestEnv()
	require.NoError(t, err)
	t.Setenv("JUS_COMPTES_AGENTS", "user1")
	t.Setenv("JUS_LABELS_RESERVES", "étape:réservé")

	s := db.NewSession()
	reserve := &models.Label{Title: "étape:réservé", CreatedByID: 1}
	_, err = s.Insert(reserve)
	require.NoError(t, err)
	u, err := user.GetUserByID(s, 1)
	require.NoError(t, err)
	require.NoError(t, s.Commit())
	require.NoError(t, s.Close())
	session, err := auth.NewUserJWTAuthtoken(u, "test-session-id")
	require.NoError(t, err)
	const jeton = "tk_2eef46f40ebab3304919ab2e7e39993f75f29d2e" // user1, tâches : lister et modifier

	appeler := func(porteur, methode, chemin, corps string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(methode, chemin, strings.NewReader(corps))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		req.Header.Set(echo.HeaderAuthorization, "Bearer "+porteur)
		res := httptest.NewRecorder()
		e.ServeHTTP(res, req)
		return res
	}
	id := strconv.FormatInt(reserve.ID, 10)
	for _, c := range []struct{ porteur, methode, chemin, corps string }{
		{session, http.MethodPut, "/api/v1/tasks/1/labels", `{"label_id":` + id + `}`},
		{session, http.MethodPost, "/api/v1/tasks/1/labels/bulk", `{"labels":[{"id":` + id + `}]}`},
		{session, http.MethodPost, "/api/v2/tasks/1/labels", `{"label_id":` + id + `}`},
		{session, http.MethodPut, "/api/v1/labels", `{"title":"Etape:Reserve"}`},
		{session, http.MethodPost, "/api/v1/tasks/1", `{"title":"x","done":true}`},
		{jeton, http.MethodPost, "/api/v1/tasks/1", `{"title":"x","done":true}`},
		{session, http.MethodPost, "/api/v1/projects/1/views/4/buckets/3/tasks", `{"task_id":1}`},
	} {
		res := appeler(c.porteur, c.methode, c.chemin, c.corps)
		assert.Equal(t, http.StatusForbidden, res.Code, c.chemin+" "+res.Body.String())
		assert.Contains(t, res.Body.String(), "réservé à une personne", c.chemin)
	}

	s = db.NewSession()
	tache, err := models.GetTaskByIDSimple(s, 1)
	require.NoError(t, err)
	assert.False(t, tache.Done)
	assert.Equal(t, "task #1", tache.Title)
	pose, err := s.Exist(&models.LabelTask{TaskID: 1, LabelID: reserve.ID})
	require.NoError(t, err)
	assert.False(t, pose)
	require.NoError(t, s.Close())

	res := appeler(jeton, http.MethodPost, "/api/v1/tasks/1", `{"title":"nouveau titre"}`)
	assert.Equal(t, http.StatusOK, res.Code, res.Body.String())
}
