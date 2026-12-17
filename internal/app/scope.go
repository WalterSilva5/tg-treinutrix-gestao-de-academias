package app

// Escopo de visibilidade por perfil (espelha api/src/scope.js).
// Aluno vê apenas o próprio cadastro e os próprios acessos.

func isOperador(u *userCtx) bool {
	return u != nil && (u.Perfil == "recepcao" || u.Perfil == "gerencia")
}

func isGerencia(u *userCtx) bool {
	return u != nil && u.Perfil == "gerencia"
}

func canSeeOperations(u *userCtx) bool {
	return isOperador(u)
}

func visiblePersons(all []*Person, u *userCtx) []*Person {
	if u == nil {
		return []*Person{}
	}
	if u.Perfil == "aluno" {
		out := []*Person{}
		for _, p := range all {
			if p.ID == u.Sub {
				out = append(out, p)
			}
		}
		return out
	}
	return all
}

func visibleEvents(all []Obj, u *userCtx) []Obj {
	if u == nil {
		return []Obj{}
	}
	if u.Perfil == "aluno" {
		out := []Obj{}
		for _, e := range all {
			if sget(e, "personId") == u.Sub {
				out = append(out, e)
			}
		}
		return out
	}
	return all
}
