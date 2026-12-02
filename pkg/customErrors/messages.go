package customErrors

// Client-facing messages, kept in one place so wording stays consistent.
const (
	MsgInternal            = "Something went wrong, please try again later"
	MsgTimeout             = "Request timed out"
	MsgInvalidBody         = "Invalid request body"
	MsgInvalidID           = "Invalid id"
	MsgRestaurantNotFound  = "Restaurant not found"
	MsgRestaurantNameTaken = "A restaurant with this name already exists"
	MsgOrderNotFound       = "Order not found"
	MsgUnknownStrategy     = "Unknown estimation strategy"
	MsgUnknownDish         = "Dish does not belong to this restaurant"
	MsgUnknownStation      = "Dish step uses a station that is not defined"
	MsgInvalidStatusChange = "Order cannot move to this status"
	MsgOrderItemsRequired  = "An order needs at least one item"
	MsgDuplicateOrderDish  = "Each dish may appear once per order; use quantity instead"
	MsgStationsRequired    = "A restaurant needs at least one station"
	MsgDishesRequired      = "A restaurant needs at least one dish"
	MsgDishStepsRequired   = "A dish needs at least one preparation step"
	MsgDuplicateName       = "Names must be unique"
	MsgNameRequired        = "Name is required"
	MsgInvalidCapacity     = "Station capacity is out of range"
	MsgInvalidStepDuration = "Step duration is out of range"
	MsgInvalidQuantity     = "Quantity is out of range"
	MsgTooManyItems        = "Too many items in one order"
	MsgNameTooLong         = "Name is too long"
)
