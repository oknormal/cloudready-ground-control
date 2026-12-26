package control

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// meet is what CloudReady says about this computer at the start of a connection.
func (c *Control) meet(as protocol.Connected) {
	before := c.runner
	c.runner, c.called = as.Runner, as.Name
	if kept := c.settings.Runner; kept != "" && kept != as.Runner && before != as.Runner {
		c.log("CloudReady says that someone else runs this computer now. No agent starts until you log out and in again")
	}
	c.stopOthers()
	c.tell()
}

// has is what CloudReady says about the products of this computer. It only names them: what opens anything is in the settings.
func (c *Control) has(all []protocol.ForProduct) {
	c.read()
	if c.broken != nil {
		return
	}
	now := c.settings
	now.Products = slices.Clone(now.Products)
	// After the update to a folder for each product, those that were here before go on in the one folder of all
	before := untold(now)
	if now.Runner == "" {
		now.Runner = c.runner
	}
	c.wanted = all
	for _, one := range all {
		if c.left[one.ID] { // it was said while there was no connection, or it is on its way
			c.out.Put(protocol.Leave{Product: one.ID})
		}
		if p := now.Product(one.ID); p != nil {
			p.Name, p.Refused = one.Name, p.Refused && one.Others != protocol.Nobody
		} else if before {
			now.Products = append(now.Products, settings.Product{ID: one.ID, Name: one.Name, Others: protocol.No})
		}
	}
	gone := func(id string) bool {
		return !slices.ContainsFunc(all, func(one protocol.ForProduct) bool { return one.ID == id })
	}
	for _, forget := range []map[string]bool{c.left, c.closed} {
		maps.DeleteFunc(forget, func(id string, _ bool) bool { return gone(id) })
	}
	var over []string
	for _, p := range now.Products {
		if gone(p.ID) {
			over = append(over, p.ID)
			c.log("CloudReady disconnected %s from this computer", p.Name)
		}
	}
	if c.forget(over...) == nil {
		now.Products = slices.DeleteFunc(now.Products, func(p settings.Product) bool { return gone(p.ID) })
	}
	people := c.peopleOf(all)
	people(&now)
	if !reflect.DeepEqual(now, c.settings) {
		found, err := c.config.Store.Change(func(s *settings.Settings) error {
			s.Runner, s.Products = now.Runner, now.Products
			people(s)
			return nil
		})
		if err != nil { // the agents of the runner go on without it, and those of others need what is in the file
			c.log("The settings couldn't be changed: %v", err)
			return
		}
		c.settings = found
		c.askAgain()
		if c.speaks >= protocol.Telling && c.link != nil && !slices.Equal(c.settings.May(), c.people) { // someone was forgotten, and only a hello says it
			c.link.Renew()
		}
	}
	// A question is over when its product is gone, and another one when it says something else about others
	if i := slices.IndexFunc(all, func(one protocol.ForProduct) bool { return one.ID == c.asked }); c.asked != "" && (i < 0 || all[i].Others != c.askedOthers) {
		c.unask()
	}
	c.askOpen()
	c.tellProducts()
	c.tell()
}

// untold says that these settings are from before there were folders for products, and that no CloudReady has named the products since.
func untold(s settings.Settings) bool {
	return s.Runner == "" && len(s.Products) == 0 && s.CommonFolder != ""
}

// products are what CloudReady hears about those that are here.
func (c *Control) products() []protocol.ToldProduct {
	list := []protocol.ToldProduct{}
	for _, p := range c.settings.Products {
		one := protocol.ToldProduct{Product: p.ID, Others: p.Others, Alone: c.settings.Alone(p.ID)}
		if folder, _ := c.settings.FolderOf(p.ID); folder != "" {
			one.Folder = settings.Show(folder)
		}
		list = append(list, one)
	}
	for _, j := range c.open() {
		if i := slices.IndexFunc(list, func(one protocol.ToldProduct) bool { return one.Product == j.Product }); i < 0 {
			list = append(list, protocol.ToldProduct{Product: j.Product, Others: protocol.StillAsked})
		} else if !j.Refused {
			list[i].Others = protocol.StillAsked
		}
	}
	return list[:min(len(list), protocol.MaxProducts)]
}

// tellProducts says it when that is different.
func (c *Control) tellProducts() {
	if now := c.products(); c.speaks >= protocol.Sharing && !slices.Equal(now, c.told) {
		c.told = now
		c.out.Put(protocol.ProductsHere{Products: now})
	}
}

// tellPrompt tells a CloudReady before Telling what the person tells every agent here, when somebody changed that in the settings.
func (c *Control) tellPrompt() {
	if now := c.settings.Prompt; c.speaks == protocol.Sharing && now != c.prompted {
		c.prompted = now
		c.out.Put(protocol.Prompt{Prompt: now})
	}
}

// onlyTold says whether nothing is different but what has a message of its own: the products with their folders, and the starting prompt.
func onlyTold(a, b settings.Settings) bool {
	if reflect.DeepEqual(a, b) {
		return false
	}
	a.Products, b.Products, a.CommonFolder, b.CommonFolder, a.Prompt, b.Prompt = nil, nil, "", "", "", ""
	return reflect.DeepEqual(a, b)
}

// folderOf is where the agents of a product work, and whether that is only for this product.
func (c *Control) folderOf(product string) (string, bool) {
	if c.settings.Product(product) == nil && (c.speaks < protocol.Sharing || untold(c.settings)) { // nobody could say yet which products there are
		return c.settings.CommonFolder, false
	}
	return c.settings.FolderOf(product)
}

// shared says why no agent of someone else can work on a product here, or nothing. It looks at how the folders are now.
func (c *Control) shared(product string) error {
	s := c.settings
	p := s.Product(product)
	switch {
	case s.Runner == "" || s.Runner != c.runner:
		return errors.New("it isn't sure who runs this computer")
	case p == nil:
		return errors.New("this computer isn't connected to that product")
	case p.Others != protocol.Yes:
		return fmt.Errorf("nobody at this computer agreed to agents of others for %s", p.Name)
	case c.sandbox(s) != protocol.SandboxOn:
		return errors.New("agents of others need the sandbox")
	case p.Folder == "":
		return fmt.Errorf("%s has no folder of its own", p.Name)
	}
	if other := s.Beside(product); other != nil {
		return fmt.Errorf("the folder of %s is that of %s too, or one of them is in the other", p.Name, other.Name)
	}
	return c.leads(p.ID, p.Folder, c.config.Programs...)
}

// leads says why the folder of a product isn't the one any more that was chosen, or nothing. An agent of another product can work around it, so it could have
// put a link there that leads to logins, or to what is of somebody else.
func (c *Control) leads(product, folder string, programs ...string) error {
	found, err := c.config.Store.Usable(folder, programs...)
	if err != nil {
		return err
	}
	// A junction of Windows isn't followed above. One that was there before is fine, but not where agents of another product could make it
	if found != folder || slices.ContainsFunc(c.settings.Products, func(other settings.Product) bool {
		theirs, _ := c.settings.FolderOf(other.ID)
		return other.ID != product && theirs != "" && settings.Linked(theirs, folder)
	}) {
		return fmt.Errorf("%s leads somewhere else now", settings.Show(folder))
	}
	return nil
}

// stopOthers stops the agents of others that couldn't start any more as they are. Those of the runner keep what they started with.
func (c *Control) stopOthers() {
	for _, a := range c.live {
		if a.by == "" || a.ctx.Err() != nil {
			continue
		}
		err := c.shared(a.product.ID)
		if folder, _ := c.folderOf(a.product.ID); err == nil && folder != a.folder {
			err = fmt.Errorf("%s has another folder now", a.product.Name)
		}
		if err != nil {
			c.log("Stopping %s: %v", a.about(), err)
			a.stop()
		}
	}
}
