package settings

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Product is one that agents can work on here.
type Product struct {
	ID   string `json:"id"`
	Name string `json:"name"` // as CloudReady calls it. Only for showing
	// Folder is only for this product, as Store.Usable gives it. Empty for one that is still in Settings.CommonFolder, or that has none yet.
	Folder string `json:"folder"`
	// Others is Yes when the person at this computer agreed to agents of others.
	Others protocol.Agreed `json:"others"`
	// Refused is about No: they were asked, and said "Only for me". They are asked again once CloudReady called it private in between.
	Refused bool `json:"refused"`
}

// Earlier is the folder of a product that was here before. It opens nothing: it is only suggested when that product comes back, such as after a new login,
// which connects this computer to none at first.
type Earlier struct {
	Product string `json:"product"`
	Folder  string `json:"folder"`
}

// Product gives the one with this id, or nil.
func (s Settings) Product(id string) *Product {
	if i := slices.IndexFunc(s.Products, func(p Product) bool { return p.ID == id }); i >= 0 {
		return &s.Products[i]
	}
	return nil
}

// FolderOf is where the agents of a product work, and `own` says that it was chosen for this product. It is empty while there is none.
func (s Settings) FolderOf(id string) (folder string, own bool) {
	p := s.Product(id)
	switch {
	case p == nil:
		return "", false
	case p.Folder != "":
		return p.Folder, true
	}
	return s.CommonFolder, false
}

// Folders are all that agents work in, each once.
func (s Settings) Folders() (list []string) {
	for _, p := range s.Products {
		if p.Folder != "" && !slices.Contains(list, p.Folder) {
			list = append(list, p.Folder)
		}
	}
	if s.CommonFolder != "" && !slices.Contains(list, s.CommonFolder) {
		list = append(list, s.CommonFolder)
	}
	return list
}

// Beside gives a product whose folder is that of this one, in it, or around it, or nil when it is alone. It follows links and looks at how it is now, so ask
// again each time that it counts.
func (s Settings) Beside(id string) *Product {
	folder, own := s.FolderOf(id)
	if folder == "" {
		return nil
	}
	for i, other := range s.Products {
		if other.ID == id {
			continue
		}
		theirs, theirOwn := s.FolderOf(other.ID)
		if theirs != "" && (!own && !theirOwn || holds(folder, theirs) || holds(theirs, folder)) {
			return &s.Products[i]
		}
	}
	return nil
}

// Common are the products that work in CommonFolder.
func (s Settings) Common() (list []Product) {
	for _, p := range s.Products {
		if p.Folder == "" && s.CommonFolder != "" {
			list = append(list, p)
		}
	}
	return list
}

// Give makes a folder the one of a product, which comes in with that when it wasn't there. The folder of all goes once nobody is in it any more.
func (s *Settings) Give(id, name, folder string) *Product {
	p := s.Product(id)
	if p == nil {
		s.Products = append(s.Products, Product{ID: id, Others: protocol.No})
		p = &s.Products[len(s.Products)-1]
	}
	p.Name, p.Folder = name, folder
	s.Earlier = slices.DeleteFunc(s.Earlier, func(e Earlier) bool { return e.Product == id })
	if len(s.Common()) == 0 && !slices.ContainsFunc(s.Earlier, func(e Earlier) bool { return e.Folder == s.CommonFolder }) {
		s.CommonFolder = ""
	}
	return p
}

// InTheWay says why a folder, as Store.Usable gives it, can't be the one of a product, or nothing. The folder of another product can't be the same, in it, or
// around it.
//
// Products that share the folder of all can each get one in that, or the last of them could never leave. Then it isn't alone until the others left too. With
// `alone` that is refused as well. `worked` is where the agents of a product worked last, or empty: what is known to be of another product isn't given away.
func (s Settings) InTheWay(id, name, folder string, alone bool, worked func(product string) string) error {
	cant := func(why string, values ...any) error {
		return fmt.Errorf("%s can’t be the folder of %s: %s. Choose one that is only for %s", Show(folder), name, fmt.Sprintf(why, values...), name)
	}
	for _, p := range s.Products {
		if p.ID == id {
			continue
		}
		theirs, own := s.FolderOf(p.ID)
		if theirs == "" {
			continue
		}
		at := worked(p.ID)
		if own || at == "" || !holds(theirs, at) {
			at = theirs
		}
		switch {
		case holds(folder, theirs) && holds(theirs, folder):
			if at != theirs {
				return cant("%s is in it, in %s", p.Name, Show(at))
			}
			return cant("it is the one of %s", p.Name)
		case holds(folder, theirs) || !own && at != theirs && holds(folder, at):
			return cant("%s is in it, in %s", p.Name, Show(at))
		case (own || alone) && holds(theirs, folder):
			return cant("it is in %s, where %s is", Show(theirs), p.Name)
		}
	}
	return nil
}

// Forget takes a product out. Only its folder is remembered.
func (s *Settings) Forget(id string) {
	folder, _ := s.FolderOf(id)
	s.Products = slices.DeleteFunc(s.Products, func(p Product) bool { return p.ID == id })
	s.Earlier = slices.DeleteFunc(s.Earlier, func(e Earlier) bool { return e.Product == id })
	if folder != "" {
		s.Earlier = append(s.Earlier, Earlier{id, folder})
		s.Earlier = s.Earlier[max(0, len(s.Earlier)-protocol.MaxProducts):]
	}
}

// Before gives the folder that a product had here before, or nothing. One that it shared with others isn't given.
func (s Settings) Before(id string) string {
	folder := ""
	for _, e := range s.Earlier {
		if e.Product == id {
			folder = e.Folder
		}
	}
	if folder == s.CommonFolder && !s.Unused(id) {
		return ""
	}
	return folder
}

// Unused says that nobody but this product is in the folder of all, or was there before.
func (s Settings) Unused(id string) bool {
	return s.CommonFolder != "" && !slices.ContainsFunc(s.Common(), func(p Product) bool { return p.ID != id }) &&
		!slices.ContainsFunc(s.Earlier, func(e Earlier) bool { return e.Product != id && e.Folder == s.CommonFolder })
}

// Alone says that a product has a folder of its own, with no other product in it, in a folder in it, or in one around it.
func (s Settings) Alone(id string) bool {
	_, own := s.FolderOf(id)
	return own && s.Beside(id) == nil
}

func (s Settings) checkProducts() error {
	if s.CommonFolder != "" && !filepath.IsAbs(s.CommonFolder) {
		return fmt.Errorf("the folder %q has to be a full path", s.CommonFolder)
	}
	if len(s.Products) > protocol.MaxProducts {
		return errors.New("there are too many products")
	}
	for _, e := range s.Earlier {
		if !filepath.IsAbs(e.Folder) {
			return fmt.Errorf("the folder %q has to be a full path", e.Folder)
		}
	}
	for i, p := range s.Products {
		switch {
		case p.ID == "" || slices.ContainsFunc(s.Products[:i], func(before Product) bool { return before.ID == p.ID }):
			return errors.New("each product needs an id of its own")
		case p.Folder != "" && !filepath.IsAbs(p.Folder):
			return fmt.Errorf("the folder %q has to be a full path", p.Folder)
		case p.Others != protocol.Yes && p.Others != protocol.No:
			return errors.New("others has to be yes or no")
		}
	}
	return nil
}
