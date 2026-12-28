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
package models

import (
	"testing"

	"code.vikunja.io/api/pkg/db"
	"code.vikunja.io/api/pkg/files"
	"code.vikunja.io/api/pkg/user"
	"code.vikunja.io/api/pkg/web"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"xorm.io/xorm"
)

// user1 est l'agent. La tâche 1 est ouverte, dans le projet 1 : vue Kanban 4,
// colonne « Done » 3. Le label 4 est ordinaire.
func jusBanc(t *testing.T) (s *xorm.Session, agent *user.User, reserve *Label) {
	t.Helper()
	db.LoadAndAssertFixtures(t)
	files.InitTestFileFixtures(t)
	t.Setenv("JUS_COMPTES_AGENTS", " User1 , autre-agent")
	t.Setenv("JUS_LABELS_RESERVES", "étape:réservé,fini")
	s = db.NewSession()
	t.Cleanup(func() { s.Close() })
	reserve = &Label{Title: "étape:réservé", CreatedByID: 1}
	_, err := s.Insert(reserve)
	require.NoError(t, err)
	return s, &user.User{ID: 1}, reserve // comme avec un jeton d'API : l'identifiant seul
}

func jusRefuse(t *testing.T, err error) {
	t.Helper()
	var refus ErrJusReserve
	require.ErrorAs(t, err, &refus)
	assert.Equal(t, 403, refus.HTTPError().HTTPCode)
}

func jusLabelsDe(t *testing.T, s *xorm.Session, tache int64) (ids []int64) {
	t.Helper()
	require.NoError(t, s.Table("label_tasks").Where("task_id = ?", tache).Cols("label_id").OrderBy("label_id").Find(&ids))
	return
}

func jusClose(t *testing.T, s *xorm.Session, tache int64) bool {
	t.Helper()
	relue := &Task{}
	_, err := s.Where("id = ?", tache).Get(relue)
	require.NoError(t, err)
	return relue.Done
}

func TestJusAgentsLabels(t *testing.T) {
	t.Run("pose unitaire", func(t *testing.T) {
		s, agent, reserve := jusBanc(t)
		avant := jusLabelsDe(t, s, 1)
		jusRefuse(t, (&LabelTask{TaskID: 1, LabelID: reserve.ID}).Create(s, agent))
		assert.Equal(t, avant, jusLabelsDe(t, s, 1))
		require.NoError(t, (&LabelTask{TaskID: 1, LabelID: 2}).Create(s, agent), "un label ordinaire passe")
		require.NoError(t, (&LabelTask{TaskID: 1, LabelID: reserve.ID}).Create(s, &user.User{ID: 2}), "une personne le peut")
	})

	t.Run("pose groupée : aucun changement", func(t *testing.T) {
		s, agent, reserve := jusBanc(t)
		avant := jusLabelsDe(t, s, 1)
		require.NotEmpty(t, avant)
		jusRefuse(t, (&LabelTaskBulk{TaskID: 1, Labels: []*Label{{ID: 2}, {ID: reserve.ID}}}).Create(s, agent))
		assert.Equal(t, avant, jusLabelsDe(t, s, 1))
	})

	t.Run("retrait permis, et label déjà posé conservé", func(t *testing.T) {
		s, agent, reserve := jusBanc(t)
		require.NoError(t, (&LabelTask{TaskID: 1, LabelID: reserve.ID}).Create(s, &user.User{ID: 2}))
		require.NoError(t, (&LabelTaskBulk{TaskID: 1, Labels: []*Label{{ID: 2}, {ID: reserve.ID}}}).Create(s, agent))
		require.NoError(t, (&LabelTask{TaskID: 1, LabelID: reserve.ID}).Delete(s, agent))
		assert.Equal(t, []int64{2}, jusLabelsDe(t, s, 1))
	})

	t.Run("création et renommage", func(t *testing.T) {
		s, agent, _ := jusBanc(t)
		for _, titre := range []string{"étape:réservé", "Étape:Réservé", " etape : reserve ", "e\u0301tape:réservé", "étape:\u200bréservé", "FINI"} {
			jusRefuse(t, (&Label{Title: titre}).Create(s, agent))
			jusRefuse(t, (&Label{ID: 1, Title: titre}).Update(s, agent))
		}
		require.NoError(t, (&Label{Title: "étape:en cours"}).Create(s, agent))
		require.NoError(t, (&Label{ID: 1, Title: "étape:en cours"}).Update(s, agent))
		require.NoError(t, (&Label{Title: "étape:réservé"}).Create(s, &user.User{ID: 2}))
	})

	t.Run("duplication", func(t *testing.T) {
		s, agent, reserve := jusBanc(t)
		require.NoError(t, (&TaskDuplicate{TaskID: 1}).Create(s, agent), "sans label réservé")
		require.NoError(t, (&LabelTask{TaskID: 1, LabelID: reserve.ID}).Create(s, &user.User{ID: 2}))
		jusRefuse(t, (&TaskDuplicate{TaskID: 1}).Create(s, agent))
		t.Setenv("JUS_COMPTES_AGENTS", "autre-agent")
		require.NoError(t, (&TaskDuplicate{TaskID: 1}).Create(s, agent))
	})

	t.Run("duplication d'un projet", func(t *testing.T) {
		s, agent, reserve := jusBanc(t)
		dupliquer := func() error {
			pd := &ProjectDuplicate{ProjectID: 1}
			peut, err := pd.CanCreate(s, agent)
			require.NoError(t, err)
			require.True(t, peut)
			return pd.Create(s, agent)
		}
		jusRefuse(t, dupliquer()) // une tâche du projet est close
		_, err := s.Where("project_id = 1").Cols("done").Update(&Task{Done: false})
		require.NoError(t, err)
		_, err = s.Insert(&LabelTask{TaskID: 1, LabelID: reserve.ID})
		require.NoError(t, err)
		jusRefuse(t, dupliquer()) // une tâche porte un label réservé
		_, err = s.Where("label_id = ?", reserve.ID).Delete(&LabelTask{})
		require.NoError(t, err)
		require.NoError(t, dupliquer())
	})
}

func TestJusAgentsCloture(t *testing.T) {
	t.Run("mise à jour unitaire et groupée", func(t *testing.T) {
		s, agent, _ := jusBanc(t)
		jusRefuse(t, (&Task{ID: 1, Title: "x", Done: true}).Update(s, agent))
		jusRefuse(t, (&BulkTask{TaskIDs: []int64{1}, Fields: []string{"done"}, Values: &Task{Done: true}}).Update(s, agent))
		assert.False(t, jusClose(t, s, 1))
		require.NoError(t, (&Task{ID: 1, Title: "nouveau titre"}).Update(s, agent))
		require.NoError(t, (&BulkTask{TaskIDs: []int64{1}, Fields: []string{"title"}, Values: &Task{Title: "y", Done: true}}).Update(s, agent))
		assert.False(t, jusClose(t, s, 1))
	})

	t.Run("projet sans colonne « Done »", func(t *testing.T) {
		s, agent, _ := jusBanc(t)
		_, err := s.Where("project_id = 1").Cols("done_bucket_id").Update(&ProjectView{DoneBucketID: 0})
		require.NoError(t, err)
		jusRefuse(t, (&Task{ID: 1, Title: "x", Done: true}).Update(s, agent))
		jusRefuse(t, (&BulkTask{TaskIDs: []int64{1}, Fields: []string{"done"}, Values: &Task{Done: true}}).Update(s, agent))
		assert.False(t, jusClose(t, s, 1))
	})

	t.Run("tâche déjà close : modifiable et rouvrable", func(t *testing.T) {
		s, agent, _ := jusBanc(t)
		require.NoError(t, (&Task{ID: 2, Title: "x", Done: true}).Update(s, agent))
		require.NoError(t, (&Task{ID: 2, Title: "x", Done: false}).Update(s, agent))
		assert.False(t, jusClose(t, s, 2))
	})

	t.Run("colonne « Done »", func(t *testing.T) {
		s, agent, _ := jusBanc(t)
		vers := func(colonne int64) *TaskBucket {
			return &TaskBucket{TaskID: 1, BucketID: colonne, ProjectViewID: 4, ProjectID: 1}
		}
		jusRefuse(t, vers(3).Update(s, agent))
		assert.False(t, jusClose(t, s, 1))
		place := &TaskBucket{}
		_, err := s.Where("task_id = 1 AND project_view_id = 4").Get(place)
		require.NoError(t, err)
		assert.Equal(t, int64(1), place.BucketID)
		t.Setenv("JUS_COMPTES_AGENTS", "autre-agent")
		require.NoError(t, vers(3).Update(s, agent))
		assert.True(t, jusClose(t, s, 1))
	})

	t.Run("création", func(t *testing.T) {
		s, agent, reserve := jusBanc(t)
		avant, err := s.Count(&Task{})
		require.NoError(t, err)
		jusRefuse(t, (&Task{Title: "x", ProjectID: 1, Done: true}).Create(s, agent))
		jusRefuse(t, (&Task{Title: "x", ProjectID: 1, Labels: []*Label{{ID: reserve.ID}}}).Create(s, agent))
		jusRefuse(t, (&Task{Title: "x", ProjectID: 1, Labels: []*Label{{Title: "Fini"}}}).Create(s, agent))
		apres, err := s.Count(&Task{})
		require.NoError(t, err)
		assert.Equal(t, avant, apres)
		require.NoError(t, (&Task{Title: "x", ProjectID: 1}).Create(s, agent))
		jusRefuse(t, (&Task{Title: "x", ProjectID: 1, BucketID: 3}).Create(s, agent)) // colonne « Done »
	})
}

func TestJusAgentsIdentite(t *testing.T) {
	s, _, _ := jusBanc(t)
	robot := &user.User{Username: "bot-essai", BotOwnerID: 1}
	_, err := s.Insert(robot)
	require.NoError(t, err)
	partage, err := GetLinkShareByID(s, 2)
	require.NoError(t, err)

	for nom, a := range map[string]web.Auth{"compte": &user.User{ID: 1}, "robot": &user.User{ID: robot.ID},
		"lien de partage": partage, "lien vu comme un compte": &user.User{ID: -2}} {
		agent, err := jusCompteListe(s, a, "JUS_COMPTES_AGENTS")
		require.NoError(t, err, nom)
		assert.Equal(t, "user1", agent, nom)
	}
	for nom, a := range map[string]web.Auth{"personne": &user.User{ID: 2}, "nom usurpé": &user.User{ID: 2, Username: "user1"}} {
		agent, err := jusCompteListe(s, a, "JUS_COMPTES_AGENTS")
		require.NoError(t, err, nom)
		assert.Empty(t, agent, nom)
	}
}

// Un assistant : labels de sa liste refusés, clôture et autres labels permis.
func TestJusAgentsAssistant(t *testing.T) {
	banc := func(t *testing.T) (*xorm.Session, *user.User, *Label, *Label) {
		s, assistant, valide := jusBanc(t)
		t.Setenv("JUS_COMPTES_AGENTS", "autre-agent")
		t.Setenv("JUS_COMPTES_ASSISTANTS", "User1")
		t.Setenv("JUS_LABELS_RESERVES_ASSISTANTS", "étape:réservé")
		fini := &Label{Title: "fini", CreatedByID: 1} // réservé aux seuls agents
		_, err := s.Insert(fini)
		require.NoError(t, err)
		return s, assistant, valide, fini
	}

	t.Run("label de sa liste refusé par tous les chemins", func(t *testing.T) {
		s, assistant, valide, _ := banc(t)
		avant := jusLabelsDe(t, s, 1)
		jusRefuse(t, (&LabelTask{TaskID: 1, LabelID: valide.ID}).Create(s, assistant))
		jusRefuse(t, (&LabelTaskBulk{TaskID: 1, Labels: []*Label{{ID: valide.ID}}}).Create(s, assistant))
		jusRefuse(t, (&Task{Title: "x", ProjectID: 1, Labels: []*Label{{ID: valide.ID}}}).Create(s, assistant))
		jusRefuse(t, (&Label{Title: "Étape : Réservé"}).Create(s, assistant))
		jusRefuse(t, (&Label{ID: 1, Title: "étape:réservé"}).Update(s, assistant))
		assert.Equal(t, avant, jusLabelsDe(t, s, 1))
	})

	t.Run("son circuit normal : label validé retiré, fini posé, tâche close", func(t *testing.T) {
		s, assistant, valide, fini := banc(t)
		require.NoError(t, (&LabelTask{TaskID: 1, LabelID: valide.ID}).Create(s, &user.User{ID: 2}))
		require.NoError(t, (&LabelTask{TaskID: 1, LabelID: fini.ID}).Create(s, assistant))
		require.NoError(t, (&LabelTask{TaskID: 1, LabelID: valide.ID}).Delete(s, assistant))
		require.NoError(t, (&Task{ID: 1, Title: "x", Done: true}).Update(s, assistant))
		assert.True(t, jusClose(t, s, 1))
	})

	t.Run("sans compte d'agent listé", func(t *testing.T) {
		s, assistant, valide, _ := banc(t)
		t.Setenv("JUS_COMPTES_AGENTS", "")
		jusRefuse(t, (&LabelTask{TaskID: 1, LabelID: valide.ID}).Create(s, assistant))
		require.NoError(t, (&LabelTask{TaskID: 1, LabelID: valide.ID}).Create(s, &user.User{ID: 2}))
	})

	t.Run("dans les deux listes : les deux règles", func(t *testing.T) {
		s, assistant, _, fini := banc(t)
		t.Setenv("JUS_COMPTES_AGENTS", "user1")
		jusRefuse(t, (&LabelTask{TaskID: 1, LabelID: fini.ID}).Create(s, assistant))
		jusRefuse(t, (&Task{ID: 1, Title: "x", Done: true}).Update(s, assistant))
	})
}

func TestJusAgentsReglagesVides(t *testing.T) {
	s, agent, reserve := jusBanc(t)
	t.Setenv("JUS_COMPTES_AGENTS", " , ")
	require.NoError(t, (&LabelTask{TaskID: 1, LabelID: reserve.ID}).Create(s, agent))
	require.NoError(t, (&Task{ID: 1, Title: "x", Done: true}).Update(s, agent))
	assert.True(t, jusClose(t, s, 1))
}
