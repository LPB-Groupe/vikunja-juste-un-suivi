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

// Comptes d'agents : ce qu'un programme n'a pas le droit de décider.
//
// Un agent (programme qui travaille avec son propre compte) lit, commente et
// fait avancer ses tâches. Valider et clore restent à une personne. Vikunja ne
// sait pas l'exprimer : qui peut écrire dans un projet peut y poser n'importe
// quel label et clore n'importe quelle tâche. Deux réglages le complètent :
//
//	JUS_COMPTES_AGENTS   noms d'utilisateur, séparés par des virgules
//	JUS_LABELS_RESERVES  titres de labels, séparés par des virgules
//
// Un compte de la première liste ne peut ni clore une tâche, ni poser, créer ou
// renommer un label pour lui donner un titre de la seconde. La règle suit aussi
// ce que l'agent crée : ses comptes robots et ses liens de partage. Retirer un
// label réservé et rouvrir une tâche restent permis.
//
// Une seconde paire de réglages vaut pour un assistant, qui mène ses tâches
// jusqu'au bout et peut donc les clore, mais ne doit pas les valider :
//
//	JUS_COMPTES_ASSISTANTS          noms d'utilisateur
//	JUS_LABELS_RESERVES_ASSISTANTS  titres de labels
//
// Mêmes règles sur les labels, sans celle de la clôture. Un compte présent dans
// les deux listes suit les deux. Sans aucun compte listé, rien ne change.
//
// Les gardes sont posées dans les fonctions par où passent toutes les routes
// (v1, v2, CalDAV, import, duplication), et non dans les routes elles-mêmes.

import (
	"net/http"
	"os"
	"strings"
	"unicode"

	"code.vikunja.io/api/pkg/log"
	"code.vikunja.io/api/pkg/user"
	"code.vikunja.io/api/pkg/web"

	"golang.org/x/text/unicode/norm"
	"xorm.io/xorm"
)

// ErrJusReserve : geste réservé à une personne, demandé par un compte d'agent.
type ErrJusReserve struct {
	Message string
}

func (err ErrJusReserve) Error() string {
	return err.Message
}

// HTTPError rend un 403 avec le motif en clair.
func (err ErrJusReserve) HTTPError() web.HTTPError {
	return web.HTTPError{HTTPCode: http.StatusForbidden, Code: ErrorCodeGenericForbidden, Message: err.Message}
}

// jusNormaliser ignore ce que l'œil ne distingue pas : casse, accents, espaces
// et caractères invisibles.
func jusNormaliser(texte string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) || unicode.IsControl(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFKD.String(texte))
}

func jusListe(variable string, normaliser func(string) string) map[string]bool {
	liste := map[string]bool{}
	for _, element := range strings.Split(os.Getenv(variable), ",") {
		if element = normaliser(strings.TrimSpace(element)); element != "" {
			liste[element] = true
		}
	}
	return liste
}

// jusRegles : qui (variable des comptes) ne peut pas poser quoi (variable des labels).
var jusRegles = []struct{ comptes, labels string }{
	{"JUS_COMPTES_AGENTS", "JUS_LABELS_RESERVES"},
	{"JUS_COMPTES_ASSISTANTS", "JUS_LABELS_RESERVES_ASSISTANTS"},
}

// jusCompteListe rend le nom du compte listé derrière une requête, ou rien.
// Le compte est relu en base : avec un jeton d'API, il peut se réduire à son
// identifiant.
func jusCompteListe(s *xorm.Session, a web.Auth, variable string) (string, error) {
	comptes := jusListe(variable, strings.ToLower)
	if len(comptes) == 0 || a == nil {
		return "", nil
	}

	id := a.GetID()
	if id < 0 { // lien de partage : la personne qui l'a créé
		partage := &LinkSharing{}
		if _, err := s.Where("id = ?", -id).Cols("id", "shared_by_id").Get(partage); err != nil {
			return "", err
		}
		id = partage.SharedByID
	}

	// Au plus deux tours : le compte, puis le propriétaire si c'est un robot.
	for tour := 0; tour < 2 && id > 0; tour++ {
		u := &user.User{}
		trouve, err := s.Where("id = ?", id).Cols("id", "username", "bot_owner_id").Get(u)
		if err != nil {
			return "", err
		}
		if !trouve {
			return "", nil
		}
		if comptes[strings.ToLower(u.Username)] {
			return u.Username, nil
		}
		id = u.BotOwnerID
	}
	return "", nil
}

func jusRefus(agent, action string, tache int64, label string) error {
	log.Warningf("[jus] refus : compte=%q action=%q tache=%d label=%q", agent, action, tache, label)
	if label == "" {
		return ErrJusReserve{"Clore une tâche est réservé à une personne : le compte d'agent « " + agent + " » ne le peut pas."}
	}
	return ErrJusReserve{"Le label « " + label + " » est réservé à une personne : le compte d'agent « " + agent + " » ne peut pas le poser."}
}

// jusRefuserTitres refuse à un compte listé un label au titre réservé.
func jusRefuserTitres(s *xorm.Session, a web.Auth, action string, tache int64, titres ...string) error {
	for _, regle := range jusRegles {
		reserves := jusListe(regle.labels, jusNormaliser)
		for _, titre := range titres {
			if !reserves[jusNormaliser(titre)] {
				continue
			}
			compte, err := jusCompteListe(s, a, regle.comptes)
			if err != nil {
				return err
			}
			if compte != "" {
				return jusRefus(compte, action, tache, titre)
			}
		}
	}
	return nil
}

// jusRefuserLabels : même règle, pour des labels connus par leur identifiant.
func jusRefuserLabels(s *xorm.Session, a web.Auth, action string, tache int64, ids ...int64) error {
	if len(ids) == 0 || os.Getenv("JUS_COMPTES_AGENTS")+os.Getenv("JUS_COMPTES_ASSISTANTS") == "" {
		return nil
	}
	labels := []*Label{}
	if err := s.In("id", ids).Cols("id", "title").Find(&labels); err != nil {
		return err
	}
	titres := make([]string, 0, len(labels))
	for _, l := range labels {
		titres = append(titres, l.Title)
	}
	return jusRefuserTitres(s, a, action, tache, titres...)
}

// jusRefuserAjouts ne regarde que les labels que la tâche ne porte pas encore.
func jusRefuserAjouts(s *xorm.Session, a web.Auth, t *Task, labels []*Label) error {
	portes := make(map[int64]bool, len(t.Labels))
	for _, l := range t.Labels {
		portes[l.ID] = true
	}
	ajouts := []int64{}
	for _, l := range labels {
		if l != nil && !portes[l.ID] {
			ajouts = append(ajouts, l.ID)
		}
	}
	return jusRefuserLabels(s, a, "poser", t.ID, ajouts...)
}

// jusRefuserLabelsCopies : duplication d'une tâche ou d'un projet.
func jusRefuserLabelsCopies(s *xorm.Session, a web.Auth, copies []*LabelTask) error {
	ids := make([]int64, 0, len(copies))
	for _, lt := range copies {
		ids = append(ids, lt.LabelID)
	}
	return jusRefuserLabels(s, a, "dupliquer", 0, ids...)
}

// jusRefuserCloture refuse à un compte d'agent de clore une tâche.
func jusRefuserCloture(s *xorm.Session, a web.Auth, tache int64) error {
	agent, err := jusCompteListe(s, a, "JUS_COMPTES_AGENTS")
	if err != nil {
		return err
	}
	if agent != "" {
		return jusRefus(agent, "clore", tache, "")
	}
	return nil
}

// jusRefuserCreation : tâches créées closes, ou avec un label réservé.
func jusRefuserCreation(s *xorm.Session, a web.Auth, taches []*Task) error {
	for _, t := range taches {
		if t.Done {
			if err := jusRefuserCloture(s, a, 0); err != nil {
				return err
			}
		}
		for _, l := range t.Labels {
			if l == nil {
				continue
			}
			if err := jusRefuserTitres(s, a, "créer une tâche", 0, l.Title); err != nil {
				return err
			}
			if err := jusRefuserLabels(s, a, "créer une tâche", 0, l.ID); err != nil {
				return err
			}
		}
	}
	return nil
}
